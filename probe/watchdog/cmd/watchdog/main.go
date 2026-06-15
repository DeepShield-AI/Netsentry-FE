// watchdog 是 SiteGuard 的独立守护进程，负责：
//   - 监控 capture/agent 进程存活
//   - 进程异常时自动重启 + 记录告警
//   - 独立采集系统资源（不依赖 agent）
//   - 将健康状态写入 ClickHouse
//
// 设计原则：自身极简、几乎不会崩溃，由 systemd Restart=always 兜底。

package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"siteguard/probe/shared/logging"

	"siteguard/probe/watchdog/internal/alerter"
	"siteguard/probe/watchdog/internal/config"
	"siteguard/probe/watchdog/internal/persistence"
	"siteguard/probe/watchdog/internal/scrape"
	"siteguard/probe/watchdog/internal/supervisor"
	"siteguard/probe/watchdog/internal/sysmon"
)

func main() {
	cfgPath := flag.String("config", "/root/SiteGuard/config/config.yaml", "config path (unified or legacy watchdog.yaml)")
	listen := flag.String("listen", ":7090", "HTTP status listen address")
	flag.Parse()

	// Load config
	cfg, err := config.Load(*cfgPath)
	if err != nil {
		slog.Error("config load failed", "err", err)
		os.Exit(1)
	}

	// Setup structured logging with daily rotation
	if cfg.LogDir != "" {
		cleanup, logErr := logging.Setup(cfg.LogDir, "watchdog", cfg.LogLevel)
		if logErr != nil {
			slog.Warn("log file setup failed, using stderr", "err", logErr)
		} else {
			defer cleanup()
		}
	}

	slog.Info("watchdog starting",
		"processes", len(cfg.Processes),
		"interval", cfg.CheckInterval,
		"listen", *listen,
	)

	// Initialize alerter
	alt, err := alerter.New(cfg.Alerting.LogFile, cfg.Alerting.WebhookURL, cfg.Alerting.SilenceDuration)
	if err != nil {
		slog.Error("alerter init failed", "err", err)
		os.Exit(1)
	}
	defer alt.Close()

	// Initialize supervisor
	sup := supervisor.New(cfg.Processes, alt.Send)

	// Initialize agent scraper
	agentURL := cfg.AgentURL
	if agentURL == "" {
		agentURL = "http://127.0.0.1:7080"
	}
	agentScraper := scrape.New(agentURL)

	// Initialize persistence (optional)
	pw, err := persistence.New(cfg.ClickHouse.DSN, cfg.ClickHouse.TenantID, cfg.ClickHouse.ProbeID)
	if err != nil {
		slog.Warn("persistence disabled", "err", err)
		// Continue without persistence
	}
	if pw != nil {
		defer pw.Close()
	}

	// Context for graceful shutdown
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	// Start HTTP status server
	mux := http.NewServeMux()
	mux.HandleFunc("/status", statusHandler(sup, cfg, agentScraper))
	srv := &http.Server{Addr: *listen, Handler: mux, ReadHeaderTimeout: 3 * time.Second}
	go func() {
		if err := srv.ListenAndServe(); err != http.ErrServerClosed {
			slog.Error("http server error", "err", err)
		}
	}()

	// Main loop
	ticker := time.NewTicker(cfg.CheckInterval)
	defer ticker.Stop()

	slog.Info("watchdog running", "check_interval", cfg.CheckInterval)

	for {
		select {
		case <-ctx.Done():
			slog.Info("watchdog shutting down")
			srv.Shutdown(context.Background())
			return
		case <-ticker.C:
			// 1. Check processes
			sup.Check(ctx)

			// 2. Scrape agent pipeline + store stats
			scrapeCtx, scrapeCancel := context.WithTimeout(ctx, 3*time.Second)
			agentStats := agentScraper.Fetch(scrapeCtx)
			scrapeCancel()

			// 3. Collect system resources
			sys := sysmon.Collect(cfg.Sysmon.Iface, cfg.Sysmon.PcapDir)

			// 4. Determine overall status
			status, reasons := determineStatus(sup, sys, cfg, agentStats)

			// 5. Alert on issues
			for _, r := range reasons {
				level := "warning"
				if status == "critical" {
					level = "critical"
				}
				alt.Send(level, r)
			}

			// 6. Persist to ClickHouse
			if pw != nil {
				states := sup.States()
				pCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
				pw.WriteHealth(pCtx, status, sys, states, agentStats)
				cancel()
			}
		}
	}
}

func determineStatus(sup *supervisor.Supervisor, sys sysmon.Snapshot, cfg *config.Config, agent scrape.AgentStats) (string, []string) {
	var reasons []string

	states := sup.States()
	for key, ps := range states {
		if !ps.Alive {
			reasons = append(reasons, fmt.Sprintf("%s 进程未响应 (连续失败 %d 次, 已重启 %d 次)", key, ps.ConsecFails, ps.TotalRestarts))
		}
	}

	// IPC drop rate check (from agent scrape)
	if agent.OK && agent.IpcDropRate > 0.01 {
		reasons = append(reasons, fmt.Sprintf("IPC 丢包率高 (%.2f%%)", agent.IpcDropRate*100))
	}

	// Disk checks
	criticalBytes := uint64(cfg.Sysmon.DiskCriticalMB) * 1024 * 1024
	warnBytes := uint64(cfg.Sysmon.DiskWarnGB) * 1024 * 1024 * 1024
	if sys.DiskFreeBytes > 0 && sys.DiskFreeBytes < criticalBytes {
		reasons = append(reasons, fmt.Sprintf("磁盘空间严重不足 (剩余 %d MB)", sys.DiskFreeBytes/1024/1024))
	} else if sys.DiskFreeBytes > 0 && sys.DiskFreeBytes < warnBytes {
		reasons = append(reasons, fmt.Sprintf("磁盘空间偏低 (剩余 %.1f GB)", float64(sys.DiskFreeBytes)/1024/1024/1024))
	}

	// Interface check
	if !sys.IfaceLinkUp {
		reasons = append(reasons, "网卡 link down")
	}

	// Determine overall status
	if !sup.AllAlive() {
		return "critical", reasons
	}
	if len(reasons) > 0 {
		return "degraded", reasons
	}
	return "ok", nil
}

func statusHandler(sup *supervisor.Supervisor, cfg *config.Config, agentScraper *scrape.Scraper) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		sys := sysmon.Collect(cfg.Sysmon.Iface, cfg.Sysmon.PcapDir)
		agentStats := agentScraper.Fetch(ctx)
		status, reasons := determineStatus(sup, sys, cfg, agentStats)
		states := sup.States()

		procs := make(map[string]any)
		for k, ps := range states {
			procs[k] = map[string]any{
				"alive":          ps.Alive,
				"consec_fails":   ps.ConsecFails,
				"total_restarts": ps.TotalRestarts,
				"last_restart":   ps.LastRestart,
				"last_check":     ps.LastCheck,
			}
		}

		resp := map[string]any{
			"status":           status,
			"reasons":          reasons,
			"processes":        procs,
			"uptime_seconds":   sys.UptimeSeconds,
			"cpu_percent":      sys.CPUPercent,
			"mem_used_bytes":   sys.MemUsedBytes,
			"mem_total_bytes":  sys.MemTotalBytes,
			"disk_free_bytes":  sys.DiskFreeBytes,
			"disk_total_bytes": sys.DiskTotalBytes,
			"iface_link_up":    sys.IfaceLinkUp,
			"agent_stats":      agentStats,
		}

		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(resp)
	}
}
