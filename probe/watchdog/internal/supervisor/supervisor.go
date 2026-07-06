package supervisor

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"

	"netsentry/probe/watchdog/internal/config"
)

// ProcessState tracks one monitored process.
type ProcessState struct {
	Name          string
	Cfg           config.ProcessConfig
	Alive         bool
	ConsecFails   int
	TotalRestarts int
	LastRestart   time.Time
	LastCheck     time.Time
	Pid           int
}

// Supervisor monitors and restarts configured processes.
type Supervisor struct {
	mu        sync.RWMutex
	processes map[string]*ProcessState
	onAlert   func(level, msg string)
}

func New(procs map[string]config.ProcessConfig, onAlert func(level, msg string)) *Supervisor {
	s := &Supervisor{
		processes: make(map[string]*ProcessState, len(procs)),
		onAlert:   onAlert,
	}
	for key, cfg := range procs {
		s.processes[key] = &ProcessState{
			Name:  cfg.Name,
			Cfg:   cfg,
			Alive: true, // assume alive at start
		}
	}
	return s
}

// Check runs one health check cycle for all processes.
func (s *Supervisor) Check(ctx context.Context) {
	s.mu.Lock()
	defer s.mu.Unlock()

	for key, ps := range s.processes {
		alive := s.checkProcess(ctx, ps)
		ps.LastCheck = time.Now()

		if alive {
			ps.Alive = true
			ps.ConsecFails = 0
		} else {
			ps.ConsecFails++
			if ps.ConsecFails >= ps.Cfg.FailThreshold {
				ps.Alive = false
				s.handleDead(key, ps)
			}
		}
	}
}

func (s *Supervisor) checkProcess(ctx context.Context, ps *ProcessState) bool {
	switch ps.Cfg.Check {
	case "http":
		return s.checkHTTP(ctx, ps.Cfg.HTTPUrl)
	case "systemd":
		return s.checkSystemd(ps.Cfg.SystemdUnit)
	case "process_name":
		return s.checkProcessName(ps.Cfg.Name)
	default:
		return s.checkProcessName(ps.Cfg.Name)
	}
}

func (s *Supervisor) checkHTTP(ctx context.Context, url string) bool {
	if url == "" {
		return true
	}
	client := &http.Client{Timeout: 3 * time.Second}
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return false
	}
	resp, err := client.Do(req)
	if err != nil {
		return false
	}
	resp.Body.Close()
	return resp.StatusCode < 500
}

func (s *Supervisor) checkProcessName(name string) bool {
	if name == "" {
		return true
	}
	// Use /proc scan — look for process with matching comm or cmdline
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return false
	}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		// Skip non-numeric entries
		if e.Name()[0] < '0' || e.Name()[0] > '9' {
			continue
		}
		cmdline, err := os.ReadFile(fmt.Sprintf("/proc/%s/cmdline", e.Name()))
		if err != nil {
			continue
		}
		cmd := strings.ReplaceAll(string(cmdline), "\x00", " ")
		if strings.Contains(cmd, name) {
			return true
		}
	}
	return false
}

func (s *Supervisor) handleDead(key string, ps *ProcessState) {
	if ps.TotalRestarts >= ps.Cfg.MaxRestarts {
		msg := fmt.Sprintf("[CRITICAL] %s 已死亡，超过最大重启次数 (%d)，不再自动重启",
			ps.Name, ps.Cfg.MaxRestarts)
		slog.Error(msg)
		if s.onAlert != nil {
			s.onAlert("critical", msg)
		}
		return
	}

	// Attempt restart
	msg := fmt.Sprintf("[WARNING] %s 无响应（连续 %d 次），正在重启 (第 %d 次)",
		ps.Name, ps.ConsecFails, ps.TotalRestarts+1)
	slog.Warn(msg)
	if s.onAlert != nil {
		s.onAlert("warning", msg)
	}

	// Delay before restart
	time.Sleep(time.Duration(ps.Cfg.RestartDelay) * time.Second)

	err := s.restart(ps)
	if err != nil {
		errMsg := fmt.Sprintf("[ERROR] %s 重启失败: %v", ps.Name, err)
		slog.Error(errMsg)
		if s.onAlert != nil {
			s.onAlert("error", errMsg)
		}
	} else {
		ps.TotalRestarts++
		ps.LastRestart = time.Now()
		ps.ConsecFails = 0
		infoMsg := fmt.Sprintf("[INFO] %s 已重启成功 (第 %d 次)", ps.Name, ps.TotalRestarts)
		slog.Info(infoMsg)
		if s.onAlert != nil {
			s.onAlert("info", infoMsg)
		}
	}
}

func (s *Supervisor) restart(ps *ProcessState) error {
	// systemd-managed services: use systemctl restart
	if ps.Cfg.Check == "systemd" && ps.Cfg.SystemdUnit != "" {
		return s.restartSystemd(ps)
	}

	if ps.Cfg.Cmd == "" {
		return fmt.Errorf("no cmd configured for %s", ps.Name)
	}
	cmd := exec.Command(ps.Cfg.Cmd, ps.Cfg.Args...)
	cmd.Stdout = nil
	cmd.Stderr = nil
	cmd.SysProcAttr = nil
	// Detach: start in background
	if err := cmd.Start(); err != nil {
		return err
	}
	ps.Pid = cmd.Process.Pid
	// Release the process so it doesn't become zombie
	go cmd.Wait()
	return nil
}

// checkSystemd checks if a systemd unit is active.
func (s *Supervisor) checkSystemd(unit string) bool {
	if unit == "" {
		return true
	}
	out, err := exec.Command("systemctl", "is-active", unit).Output()
	if err != nil {
		return false
	}
	return strings.TrimSpace(string(out)) == "active"
}

// restartSystemd restarts a systemd service unit.
func (s *Supervisor) restartSystemd(ps *ProcessState) error {
	cmd := exec.Command("systemctl", "restart", ps.Cfg.SystemdUnit)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("systemctl restart %s: %v (%s)", ps.Cfg.SystemdUnit, err, strings.TrimSpace(string(out)))
	}
	slog.Info("systemd service restarted", "unit", ps.Cfg.SystemdUnit)
	return nil
}

// States returns a snapshot of all process states.
func (s *Supervisor) States() map[string]ProcessState {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make(map[string]ProcessState, len(s.processes))
	for k, v := range s.processes {
		out[k] = *v
	}
	return out
}

// AllAlive returns true if all monitored processes are alive.
func (s *Supervisor) AllAlive() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, ps := range s.processes {
		if !ps.Alive {
			return false
		}
	}
	return true
}
