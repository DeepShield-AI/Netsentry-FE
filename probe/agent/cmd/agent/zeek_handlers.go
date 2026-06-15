package main

import (
	"net/http"
	"strconv"
)

// registerZeekHandlers registers Zeek analysis REST API endpoints on the given mux.
func registerZeekHandlers(mux *http.ServeMux) {
	mux.HandleFunc("/zeek/conn", handleZeekConn)
	mux.HandleFunc("/zeek/dns", handleZeekDNS)
	mux.HandleFunc("/zeek/http", handleZeekHTTP)
	mux.HandleFunc("/zeek/ssl", handleZeekSSL)
	mux.HandleFunc("/zeek/files", handleZeekFiles)
	mux.HandleFunc("/zeek/stats", handleZeekStats)
}

func handleZeekConn(w http.ResponseWriter, r *http.Request) {
	limit := zeekQueryInt(r, "limit", 50)
	rows, err := zeekStore.QueryZeekConn(r.Context(), limit)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, rows)
}

func handleZeekDNS(w http.ResponseWriter, r *http.Request) {
	limit := zeekQueryInt(r, "limit", 50)
	rows, err := zeekStore.QueryZeekDNS(r.Context(), limit)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, rows)
}

func handleZeekHTTP(w http.ResponseWriter, r *http.Request) {
	limit := zeekQueryInt(r, "limit", 50)
	rows, err := zeekStore.QueryZeekHTTP(r.Context(), limit)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, rows)
}

func handleZeekSSL(w http.ResponseWriter, r *http.Request) {
	limit := zeekQueryInt(r, "limit", 50)
	rows, err := zeekStore.QueryZeekSSL(r.Context(), limit)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, rows)
}

func handleZeekFiles(w http.ResponseWriter, r *http.Request) {
	limit := zeekQueryInt(r, "limit", 50)
	rows, err := zeekStore.QueryZeekFiles(r.Context(), limit)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, rows)
}

func handleZeekStats(w http.ResponseWriter, r *http.Request) {
	stats, err := zeekStore.QueryZeekStats(r.Context())
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, stats)
}

func zeekQueryInt(r *http.Request, key string, def int) int {
	s := r.URL.Query().Get(key)
	if s == "" {
		return def
	}
	n, err := strconv.Atoi(s)
	if err != nil || n <= 0 {
		return def
	}
	return n
}
