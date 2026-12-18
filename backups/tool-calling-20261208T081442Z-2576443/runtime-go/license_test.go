package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"testing"
 "net/http/httptest"
	"time"
)

func TestLicenseValidation(t *testing.T) {
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	now := time.Now().UTC()
	c := licenseClaims{1, "FrothAI Gateway", "test", "Customer", now, now, now.AddDate(1, 0, 0)}
	wrap := func(c licenseClaims) []byte {
		p, _ := json.Marshal(c)
		b, _ := json.Marshal(licenseEnvelope{base64.StdEncoding.EncodeToString(p), base64.StdEncoding.EncodeToString(ed25519.Sign(priv, p))})
		return b
	}
	key := []byte(base64.StdEncoding.EncodeToString(pub))
	doc := wrap(c)
	if _, e := verifyLicense(doc, key, now); e != nil {
		t.Fatal(e)
	}
	if _, e := verifyLicense(doc, key, c.ExpiresAt); e == nil {
		t.Fatal("expired accepted")
	}
	if _, e := verifyLicense(doc, key, now.Add(-time.Hour)); e == nil {
		t.Fatal("future accepted")
	}
	other, _, _ := ed25519.GenerateKey(rand.Reader)
	if _, e := verifyLicense(doc, []byte(base64.StdEncoding.EncodeToString(other)), now); e == nil {
		t.Fatal("wrong key accepted")
	}
	c.Customer = "Tampered"
	p, _ := json.Marshal(c)
	var env licenseEnvelope
	json.Unmarshal(doc, &env)
	env.Payload = base64.StdEncoding.EncodeToString(p)
	bad, _ := json.Marshal(env)
	if _, e := verifyLicense(bad, key, now); e == nil {
		t.Fatal("tampering accepted")
	}
	c.ExpiresAt = now.AddDate(2, 0, 0)
	if _, e := verifyLicense(wrap(c), key, now); e == nil {
		t.Fatal("long term accepted")
	}
}

func TestLicenseIngressRejection(t *testing.T) {
 t.Setenv("LICENSE_REQUIRED","true")
 t.Setenv("LICENSE_FILE",t.TempDir()+"/missing.json")
 for _, path := range []string{"/v1/chat/completions","/v1/embeddings","/api/playground","/internal/infer"} {
  a:= &App{role:"control-plane"}
  r:=httptest.NewRequest("POST",path,nil)
  w:=httptest.NewRecorder()
  a.ServeHTTP(w,r)
  if w.Code!=402 {t.Fatalf("%s: expected 402, got %d",path,w.Code)}
 }
}
