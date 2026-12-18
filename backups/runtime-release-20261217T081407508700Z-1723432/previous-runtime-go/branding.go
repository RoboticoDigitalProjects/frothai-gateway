package main

import (
	"bytes"
	"encoding/json"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

func defaultBranding() Obj {
	return Obj{"productName": "FrothAI Gateway", "tagline": "AI infrastructure", "logoUrl": "/branding/assets/froth-lockup.svg", "logoMarkUrl": "/branding/assets/froth-mark.svg", "logoAlt": "Gateway logo", "headerMessage": "Single company", "footerMessage": "FrothAI Gateway · One endpoint. Every model.", "loginHeading": "Every model. One gateway.", "loginMessage": "Connect your models. Govern your traffic. Understand every request."}
}
func validateBranding(b Obj) Obj {
	allowed := defaultBranding()
	out := Obj{}
	for k, v := range b {
		if _, ok := allowed[k]; !ok {
			fail(400, "Unknown branding setting: "+k)
		}
		value, ok := v.(string)
		if !ok || len(value) > 1500 {
			fail(400, "Branding settings must be text of at most 1500 bytes")
		}
		if k == "productName" && strings.TrimSpace(value) == "" {
			fail(400, "Product name is required")
		}
		if (k == "logoUrl" || k == "logoMarkUrl") && value != "" {
			u, e := url.Parse(value)
			if e != nil || u.User != nil || u.Fragment != "" || !(strings.HasPrefix(value, "/branding/") && !strings.Contains(value, "..") || u.Scheme == "https" && u.Host != "") {
				fail(400, "Use a /branding/ image path or an HTTPS image URL")
			}
		}
		out[k] = value
	}
	return out
}
func (a *App) branding() Obj {
	b := defaultBranding()
	path := fallback(os.Getenv("UI_CONFIG_FILE"), "/etc/frothai/ui/branding.json")
	if raw, e := os.ReadFile(path); e == nil {
		file := Obj{}
		if json.Unmarshal(raw, &file) == nil {
			for k, v := range validateBranding(file) {
				b[k] = v
			}
		}
	}
	if a.db != nil {
		if row := a.first("SELECT value FROM deployment_settings WHERE id='branding_override'"); row["value"] != nil {
			var overrides Obj
			if json.Unmarshal([]byte(str(row["value"])), &overrides) == nil {
				for k, v := range validateBranding(overrides) {
					b[k] = v
				}
			}
		}
	}
	return b
}
func (a *App) brandingAPI(r *http.Request, b, who Obj) (Obj, bool) {
	if r.URL.Path != "/api/branding" {
		return nil, false
	}
	if r.Method == "GET" {
		return Obj{"data": Obj{"config": a.branding(), "file": "config/ui/branding.json", "precedence": "Portal overrides take precedence over the file. Reset overrides to return to file-based configuration."}}, true
	}
	requireCompanyAdmin(who)
	if r.Method == "DELETE" {
		a.exec("DELETE FROM deployment_settings WHERE id='branding_override'")
		return Obj{"data": Obj{"config": a.branding()}}, true
	}
	if r.Method != "PUT" {
		fail(405, "Use GET, PUT or DELETE")
	}
	config := validateBranding(b)
	a.exec("INSERT INTO deployment_settings VALUES('branding_override',$1) ON CONFLICT(id) DO UPDATE SET value=EXCLUDED.value", jsonstr(config))
	a.audit(str(who["workspace"]), "branding.updated", "portal")
	return Obj{"data": Obj{"config": a.branding()}}, true
}
func (a *App) uploadLogo(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" {
		fail(405, "Use POST")
	}
	who := a.auth(r, true)
	requireCompanyAdmin(who)
	r.Body = http.MaxBytesReader(w, r.Body, 2*1024*1024+65536)
	if r.ParseMultipartForm(2*1024*1024) != nil {
		fail(400, "Upload a PNG, JPEG or GIF image of at most 2 MiB")
	}
	defer r.MultipartForm.RemoveAll()
	file, _, e := r.FormFile("image")
	if e != nil {
		fail(400, "Image field is required")
	}
	defer file.Close()
	raw, e := io.ReadAll(io.LimitReader(file, 2*1024*1024+1))
	if e != nil || len(raw) > 2*1024*1024 {
		fail(413, "Image exceeds 2 MiB")
	}
	size, format, e := image.DecodeConfig(bytes.NewReader(raw))
	if e != nil || size.Width < 1 || size.Height < 1 || size.Width > 4096 || size.Height > 4096 {
		fail(400, "Use a valid PNG, JPEG or GIF image up to 4096×4096")
	}
	ext := map[string]string{"png": "png", "jpeg": "jpg", "gif": "gif"}[format]
	if ext == "" {
		fail(400, "Unsupported image format")
	}
	name := hash(string(raw)) + "." + ext
	directory := fallback(os.Getenv("UI_UPLOAD_DIR"), "/branding-uploads")
	if e = os.MkdirAll(directory, 0700); e != nil {
		panic(e)
	}
	if e = os.WriteFile(filepath.Join(directory, name), raw, 0600); e != nil {
		panic(e)
	}
	a.audit(str(who["workspace"]), "branding.logo_uploaded", name)
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(Obj{"logoUrl": "/branding/uploads/" + name})
}
func (a *App) servePortal(w http.ResponseWriter, r *http.Request) bool {
	if a.role != "control-plane" {
		return false
	}
	if r.URL.Path == "/ui-config.json" {
		if r.Method != "GET" {
			fail(405, "Use GET")
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		json.NewEncoder(w).Encode(a.branding())
		return true
	}
	if strings.HasPrefix(r.URL.Path, "/api/") || strings.HasPrefix(r.URL.Path, "/internal/") || r.URL.Path == "/health" || r.URL.Path == "/ready" {
		return false
	}
	if r.Method != "GET" && r.Method != "HEAD" {
		fail(405, "Use GET or HEAD")
	}
	if strings.HasPrefix(r.URL.Path, "/branding/assets/") {
		http.StripPrefix("/branding/assets/", http.FileServer(http.Dir(filepath.Join(filepath.Dir(fallback(os.Getenv("UI_CONFIG_FILE"), "/etc/frothai/ui/branding.json")), "assets")))).ServeHTTP(w, r)
		return true
	}
	if strings.HasPrefix(r.URL.Path, "/branding/uploads/") {
		name := strings.TrimPrefix(r.URL.Path, "/branding/uploads/")
		if name != filepath.Base(name) || strings.Contains(name, "..") {
			fail(404, "Image not found")
		}
		http.ServeFile(w, r, filepath.Join(fallback(os.Getenv("UI_UPLOAD_DIR"), "/branding-uploads"), name))
		return true
	}
	root := fallback(os.Getenv("PORTAL_DIR"), "/portal")
	path := filepath.Join(root, filepath.Clean("/"+r.URL.Path))
	if info, e := os.Stat(path); e != nil || info.IsDir() {
		if r.URL.Path != "/" {
			fail(404, "Asset not found")
		}
		path = filepath.Join(root, "index.html")
	}
	w.Header().Set("Cache-Control", "no-store")
	http.ServeFile(w, r, path)
	return true
}
