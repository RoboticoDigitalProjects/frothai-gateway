package main

import (
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"net/http"
	"os"
	"time"
)

// Extend system trust with the local gateway CA; public provider trust remains intact.
func gatewayTLSConfig() (*tls.Config, error) {
	config := &tls.Config{MinVersion: tls.VersionTLS12}
	if path := os.Getenv("GATEWAY_CA_FILE"); path != "" {
		pem, e := os.ReadFile(path)
		if e != nil {
			return nil, fmt.Errorf("read gateway CA: %w", e)
		}
		roots, e := x509.SystemCertPool()
		if e != nil || roots == nil {
			roots = x509.NewCertPool()
		}
		if !roots.AppendCertsFromPEM(pem) {
			return nil, fmt.Errorf("gateway CA contains no valid certificates")
		}
		config.RootCAs = roots
	}
	return config, nil
}
func trustedGatewayTransport() *http.Transport {
	config, e := gatewayTLSConfig()
	if e != nil {
		panic(e)
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.TLSClientConfig = config
	transport.Proxy = nil
	return transport
}
func gatewayHTTPClient(timeout time.Duration) *http.Client {
	return &http.Client{Transport: trustedGatewayTransport(), Timeout: timeout, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

// NGINX overwrites this header with the original client scheme. Backend TLS alone
// must not turn an intentionally supported HTTP frontend session into a Secure cookie.
func externalHTTPS(r *http.Request) bool {
	switch r.Header.Get("X-Forwarded-Proto") {
	case "https":
		return true
	case "http":
		return false
	}
	return r.TLS != nil
}
