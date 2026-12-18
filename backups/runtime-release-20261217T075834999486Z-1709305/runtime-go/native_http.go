package main

import (
	"net"
	"net/http"
	"os"
	"strings"
)

func trustedProxy(r *http.Request) bool {
	ip, _, _ := net.SplitHostPort(r.RemoteAddr)
	for _, value := range strings.Split(os.Getenv("TRUSTED_PROXY_CIDRS"), ",") {
		_, block, e := net.ParseCIDR(strings.TrimSpace(value))
		if e == nil && block.Contains(net.ParseIP(ip)) {
			return true
		}
	}
	return false
}
func prepareNativeRequest(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "same-origin")
	w.Header().Set("X-Frame-Options", "DENY")
	w.Header().Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
	if !trustedProxy(r) {
		r.Header.Del("X-Forwarded-Proto")
		ip, _, _ := net.SplitHostPort(r.RemoteAddr)
		r.Header.Set("X-Real-IP", ip)
	}
	r.Header.Del("X-Froth-Ingress")
}
