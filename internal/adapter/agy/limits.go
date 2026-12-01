package agy

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"time"

	"github.com/710leo/tokendot/internal/model"
)

// ReadLimits asks agy's built-in /usage command for the shared Gemini pool.
// The tray opens and the main window's refresh button call this on demand.
func ReadLimits(ctx context.Context, dir string) ([]model.RateLimit, error) {
	path, err := findCLI()
	if err != nil {
		return nil, fmt.Errorf("locate agy: %w", err)
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, "--print", "/usage", "--output-format", "json", "--log-file", os.DevNull)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "AGY_CLI_DISABLE_AUTO_UPDATE=true")
	cmd.WaitDelay = time.Second
	out, err := cmd.Output()
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, fmt.Errorf("agy /usage: %w", err)
	}
	return parseLimits(out, time.Now())
}

func findCLI() (string, error) {
	path, err := exec.LookPath("agy")
	if err == nil {
		return path, nil
	}
	if runtime.GOOS == "windows" {
		if local := os.Getenv("LOCALAPPDATA"); local != "" {
			return exec.LookPath(filepath.Join(local, "agy", "bin", "agy.exe"))
		}
	}
	if home, homeErr := os.UserHomeDir(); homeErr == nil {
		return exec.LookPath(filepath.Join(home, ".local", "bin", "agy"))
	}
	return "", err
}

// Each bucket names a shared model pool and window. Store the two Gemini
// buckets that contain the regular Gemini models, including Neon.
func parseLimits(b []byte, now time.Time) ([]model.RateLimit, error) {
	var report struct {
		Status   string `json:"status"`
		NumTurns int    `json:"num_turns"`
		Command  struct {
			Data struct {
				Groups []struct {
					Buckets []struct {
						ID       string   `json:"id"`
						Fraction *float64 `json:"remaining_fraction"`
						Reset    string   `json:"reset_time"`
						Disabled bool     `json:"disabled"`
					} `json:"buckets"`
				} `json:"groups"`
			} `json:"data"`
		} `json:"command"`
	}
	if err := json.Unmarshal(b, &report); err != nil {
		return nil, errors.New("invalid agy usage response")
	}
	if report.Status != "SUCCESS" || report.NumTurns != 0 {
		return nil, errors.New("agy did not complete the quota command")
	}

	windows := map[string]int64{"gemini-5h": 300, "gemini-weekly": 10080}
	var limits []model.RateLimit
	for _, group := range report.Command.Data.Groups {
		for _, b := range group.Buckets {
			mins := windows[b.ID]
			if mins == 0 || b.Disabled || b.Fraction == nil || *b.Fraction < 0 || *b.Fraction > 1 {
				continue
			}
			r := model.RateLimit{Agent: model.AgentAgy, Name: b.ID, TS: now.UnixMilli(),
				WindowMinutes: mins, UsedPercent: 100 * (1 - *b.Fraction)}
			if reset, err := time.Parse(time.RFC3339Nano, b.Reset); err == nil && reset.UnixMilli() > 0 {
				r.ResetsAt = reset.UnixMilli()
			}
			limits = append(limits, r)
			delete(windows, b.ID)
		}
	}
	if len(limits) == 0 {
		return nil, errors.New("agy returned no Gemini quota readings")
	}
	return limits, nil
}
