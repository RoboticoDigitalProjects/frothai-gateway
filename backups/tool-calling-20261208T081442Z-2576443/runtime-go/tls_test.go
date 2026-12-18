package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestLocalCATrustAndHostnameVerification(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) }))
	defer server.Close()
	t.Setenv("GATEWAY_CA_FILE", "")
	if response, e := providerClient().Get(server.URL); e == nil {
		response.Body.Close()
		t.Fatal("untrusted local certificate accepted")
	}
	path := filepath.Join(t.TempDir(), "ca.crt")
	if e := os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw}), 0600); e != nil {
		t.Fatal(e)
	}
	t.Setenv("GATEWAY_CA_FILE", path)
	for _, client := range []*http.Client{providerClient(), gatewayHTTPClient(0)} {
		response, e := client.Get(server.URL)
		if e != nil {
			t.Fatal("explicit local CA was not trusted", e)
		}
		response.Body.Close()
		if response.StatusCode != 204 {
			t.Fatal(response.StatusCode)
		}
	}
	client := gatewayHTTPClient(0)
	client.Transport.(*http.Transport).DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, server.Listener.Addr().String())
	}
	response, e := client.Get("https://wrong-name.invalid/")
	if e == nil {
		response.Body.Close()
		t.Fatal("TLS hostname verification was bypassed")
	}
	var hostnameError x509.HostnameError
	if !errors.As(e, &hostnameError) {
		t.Fatalf("expected hostname rejection, got %v", e)
	}
}
func TestInvalidLocalCAFailsClosed(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ca.crt")
	os.WriteFile(path, []byte("not a certificate"), 0600)
	t.Setenv("GATEWAY_CA_FILE", path)
	if _, e := gatewayTLSConfig(); e == nil {
		t.Fatal("invalid CA silently accepted")
	}
}

func TestCookieSchemeFollowsFrontendTLS(t *testing.T) {
	request := httptest.NewRequest("GET", "http://localhost/", nil)
	request.TLS = &tls.ConnectionState{}
	request.Header.Set("X-Forwarded-Proto", "http")
	if externalHTTPS(request) {
		t.Fatal("backend TLS overrode HTTP frontend")
	}
	request.Header.Set("X-Forwarded-Proto", "https")
	if !externalHTTPS(request) {
		t.Fatal("HTTPS frontend not secure")
	}
	request.Header.Del("X-Forwarded-Proto")
	if !externalHTTPS(request) {
		t.Fatal("direct TLS request not secure")
	}
}
