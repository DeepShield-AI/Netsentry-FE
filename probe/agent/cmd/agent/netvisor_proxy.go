package main

import (
	"io"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
)

// netvisorProxy creates a reverse proxy that forwards requests from
// /api/nv/* to the NetVisor controller backend. This proxies both
// the API endpoints (/api/nv/api/*) and the full web UI (/api/nv/*)
// so the dashboard can embed NetVisor pages in an iframe.
func netvisorProxy(target string) http.Handler {
	u, err := url.Parse(target)
	if err != nil {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, "netvisor proxy misconfigured: "+err.Error(), http.StatusBadGateway)
		})
	}

	proxy := &httputil.ReverseProxy{
		Director: func(req *http.Request) {
			req.URL.Scheme = u.Scheme
			req.URL.Host = u.Host
			// Strip /api/nv prefix → forward the remainder to the controller.
			// e.g. /api/nv/api/traffic-overview → /api/traffic-overview
			// e.g. /api/nv/ → / (serves the UI index.html)
			// e.g. /api/nv/css/app.css → /css/app.css
			req.URL.Path = strings.TrimPrefix(req.URL.Path, "/api/nv")
			if req.URL.Path == "" {
				req.URL.Path = "/"
			}
			req.Host = u.Host
		},
		ModifyResponse: func(resp *http.Response) error {
			// Allow embedding in iframe + CORS
			resp.Header.Set("Access-Control-Allow-Origin", "*")
			resp.Header.Del("X-Frame-Options")
			resp.Header.Set("Content-Security-Policy", "frame-ancestors *")
			return nil
		},
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadGateway)
			io.WriteString(w, `{"error":"netvisor_unreachable","message":"`+err.Error()+`"}`)
		},
	}

	return proxy
}
