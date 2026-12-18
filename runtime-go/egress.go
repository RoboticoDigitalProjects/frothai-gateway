package main

import (
	"net"
	"net/http"
	"time"
)

// All HTTP(S) destination hosts and IPs are permitted. Network reachability and
// TLS certificate validation still apply; redirects are not followed automatically.
func providerClient() *http.Client {
	transport := &http.Transport{
		DialContext:  (&net.Dialer{Timeout: 5 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
		MaxIdleConns: 100, MaxIdleConnsPerHost: 20, MaxConnsPerHost: 100,
		IdleConnTimeout: 60 * time.Second, TLSHandshakeTimeout: 5 * time.Second,
		ResponseHeaderTimeout: 60 * time.Second, ForceAttemptHTTP2: true,
	}
	config, e := gatewayTLSConfig()
	if e != nil {
		panic(e)
	}
	transport.TLSClientConfig = config
	return &http.Client{Transport: transport, Timeout: 60 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}
