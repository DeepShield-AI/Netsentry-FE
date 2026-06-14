// Package main 是 SiteGuard Manager (集中控制面) 的入口。
//
// 职责（路线图）：
//   M1 - 探针注册/心跳/配置下发
//   M2 - 多租户、RBAC、规则中心、告警关联
//   M3 - HA 双活、审计、SOAR 联动
//
// 当前状态：M0 骨架版，仅 HTTP healthcheck。
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"
)

const (
	appName    = "siteguard-manager"
	appVersion = "0.0.1-skeleton"
)

var startedAt = time.Now()

func main() {
	var (
		configPath = flag.String("config", "configs/manager.yaml", "path to manager config file")
		listen     = flag.String("listen", ":7090", "HTTP listen address")
		showVer    = flag.Bool("version", false, "print version and exit")
	)
	flag.Parse()

	if *showVer {
		fmt.Printf("%s %s\n", appName, appVersion)
		return
	}

	log.SetFlags(log.LstdFlags | log.Lshortfile)
	log.Printf("[%s] starting v%s (config=%s)", appName, appVersion, *configPath)

	mux := http.NewServeMux()
	mux.HandleFunc("/health", handleHealth)
	mux.HandleFunc("/version", handleVersion)

	srv := &http.Server{
		Addr:              *listen,
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	go func() {
		log.Printf("[%s] HTTP listening on %s", appName, *listen)
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("HTTP server error: %v", err)
		}
	}()

	<-ctx.Done()
	log.Printf("[%s] shutting down...", appName)

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		log.Printf("HTTP shutdown error: %v", err)
		os.Exit(1)
	}
	log.Printf("[%s] stopped", appName)
}

func handleHealth(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"service": appName,
		"version": appVersion,
		"status":  "ok",
		"uptime":  time.Since(startedAt).Round(time.Second).String(),
	})
}

func handleVersion(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{
		"service": appName,
		"version": appVersion,
	})
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}
