package mazu

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// RunDetect calls Algorithm/MAZU/detect_once.py with stdin JSON.
func RunDetect(ctx context.Context, pythonBin, scriptPath, modelDir string, windowSec float64, sequences [][matrixRows][matrixCols]float32, stats80 []float64) (verdict string, detail string, err error) {
	if len(stats80) != stats80Dim {
		return "", "", fmt.Errorf("stats80 dim got %d want %d", len(stats80), stats80Dim)
	}
	type payload struct {
		WindowSec float64                           `json:"window_sec"`
		Sequences [][matrixRows][matrixCols]float32 `json:"sequences"`
		Stats80   []float64                         `json:"stats_80"`
		ModelDir  string                            `json:"model_dir"`
	}
	body, err := json.Marshal(payload{
		WindowSec: windowSec,
		Sequences: sequences,
		Stats80:   stats80,
		ModelDir:  modelDir,
	})
	if err != nil {
		return "", "", err
	}
	if ctx == nil {
		ctx = context.Background()
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()

	cmd := exec.CommandContext(ctx, pythonBin, scriptPath)
	cmd.Stdin = bytes.NewReader(body)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return "", strings.TrimSpace(stderr.String()), fmt.Errorf("mazu python: %w", err)
	}
	line := strings.TrimSpace(stdout.String())
	if line == "" {
		return "", "", fmt.Errorf("empty python stdout stderr=%s", stderr.String())
	}
	var out struct {
		Verdict string `json:"verdict"`
		Detail  string `json:"detail"`
	}
	if err := json.Unmarshal([]byte(line), &out); err != nil {
		return "", stderr.String(), fmt.Errorf("parse python json: %w raw=%q", err, line)
	}
	return strings.TrimSpace(out.Verdict), strings.TrimSpace(out.Detail), nil
}

// ResolveDetectScript finds Algorithm/MAZU/detect_once.py.
func ResolveDetectScript(cfgScript, cwd, exeDir string) string {
	explicit := strings.TrimSpace(cfgScript)
	if explicit != "" {
		if filepath.IsAbs(explicit) {
			return explicit
		}
		for _, base := range []string{cwd, exeDir} {
			if base == "" {
				continue
			}
			p := filepath.Join(base, explicit)
			if fileExists(p) {
				pAbs, _ := filepath.Abs(p)
				return pAbs
			}
		}
		return explicit
	}
	if v := strings.TrimSpace(os.Getenv("SNIF_MAZU_DETECT_SCRIPT")); v != "" {
		return v
	}
	for _, root := range []string{cwd, exeDir} {
		dir := filepath.Clean(root)
		for step := 0; step < 8 && dir != "." && dir != "/"; step++ {
			p := filepath.Join(dir, "Algorithm", "MAZU", "detect_once.py")
			if fileExists(p) {
				pAbs, _ := filepath.Abs(p)
				return pAbs
			}
			parent := filepath.Dir(dir)
			if parent == dir {
				break
			}
			dir = parent
		}
	}
	return ""
}

func fileExists(p string) bool {
	st, err := os.Stat(p)
	return err == nil && !st.IsDir()
}

// ResolveModelDir finds Algorithm/MAZU/models by default.
func ResolveModelDir(cfgDir, cwd, exeDir string) string {
	explicit := strings.TrimSpace(cfgDir)
	if explicit != "" {
		if filepath.IsAbs(explicit) {
			return explicit
		}
		for _, base := range []string{cwd, exeDir} {
			if base == "" {
				continue
			}
			p := filepath.Join(base, explicit)
			if st, err := os.Stat(p); err == nil && st.IsDir() {
				pAbs, _ := filepath.Abs(p)
				return pAbs
			}
		}
		return explicit
	}
	if v := strings.TrimSpace(os.Getenv("SNIF_MAZU_MODEL_DIR")); v != "" {
		return v
	}
	for _, root := range []string{cwd, exeDir} {
		dir := filepath.Clean(root)
		for step := 0; step < 8 && dir != "." && dir != "/"; step++ {
			p := filepath.Join(dir, "Algorithm", "MAZU", "models")
			if st, err := os.Stat(p); err == nil && st.IsDir() {
				pAbs, _ := filepath.Abs(p)
				return pAbs
			}
			parent := filepath.Dir(dir)
			if parent == dir {
				break
			}
			dir = parent
		}
	}
	return filepath.Join(cwd, "Algorithm", "MAZU", "models")
}

// ResolvePython resolves the python3 binary path.
func ResolvePython(bin string) string {
	b := strings.TrimSpace(bin)
	if b != "" {
		return b
	}
	if v := strings.TrimSpace(os.Getenv("SNIF_MAZU_PYTHON")); v != "" {
		return v
	}
	return "python3"
}
