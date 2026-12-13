package kimicode

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/710leo/tokendot/internal/model"
)

const (
	defaultBaseURL = "https://api.kimi.com/coding/v1"
	// defaultHost is Kimi's own API host, the default base_url's.
	defaultHost   = "api.kimi.com"
	maxUsageBytes = 1 << 20
)

// ErrNotHTTPS is returned instead of sending the login token to an address
// that is not HTTPS.
var ErrNotHTTPS = errors.New("kimi usages: the address is not HTTPS; the login token is not sent")

// defaultHTTPClient is overridden in tests to avoid opening loopback sockets.
var defaultHTTPClient = &http.Client{CheckRedirect: sameHTTPSHost}

// sameHTTPSHost stops a redirect that leaves HTTPS or the host the token was
// meant for. The redirect response is then the answer, and it is not OK.
func sameHTTPSHost(req *http.Request, via []*http.Request) error {
	if len(via) >= 10 || req.URL.Scheme != "https" || req.URL.Host != via[0].URL.Host {
		return http.ErrUseLastResponse
	}
	return nil
}

// StatuslineQuotaPath returns the optional local quota cache file if Kimi Code
// home exists. TokenDot never writes or requires this file; when present,
// ingest can passively pick up readings without network requests.
func StatuslineQuotaPath() string {
	home := HomeDir()
	if home == "" {
		return ""
	}
	return filepath.Join(home, "statusline-quota.json")
}

// ReadStatuslineQuota reads a local Kimi Code quota snapshot file. The file's
// modification time is used as the reading timestamp.
func ReadStatuslineQuota(path string) ([]model.RateLimit, int64, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, 0, err
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, 0, err
	}
	mtime := info.ModTime().UnixMilli()
	limits, err := ParseLimits(b, mtime)
	if err != nil {
		return nil, mtime, err
	}
	return limits, mtime, nil
}

// QuotaSource says what a Kimi Code quota query reads and where it sends the
// token, so Settings can show it before the user turns the query on.
// Paths are empty when Kimi Code's home cannot
// be located.
type QuotaSource struct {
	// Credentials is the file whose access_token the query sends.
	Credentials string `json:"credentials"`
	// Config is the file the endpoint's base_url is read from.
	Config string `json:"config"`
	// URL is the request the query sends.
	URL string `json:"url"`
	// Snapshot is the optional status line snapshot, read without a query.
	Snapshot string `json:"snapshot"`
	// HTTPS is false when URL is not an https:// address. No query is sent
	// to such an address.
	HTTPS bool `json:"https"`
	// Default is true when URL is on Kimi's own host, api.kimi.com. Another
	// host is one the user set in Kimi Code's config, or someone else did.
	Default bool `json:"default"`
}

// classify fills in HTTPS and Default from URL.
func (q QuotaSource) classify() QuotaSource {
	u, err := url.Parse(q.URL)
	q.HTTPS = err == nil && u.Scheme == "https" && u.Host != ""
	q.Default = q.HTTPS && u.Host == defaultHost
	return q
}

// Source resolves QuotaSource for this machine, following KIMI_CODE_HOME and
// the base_url in config.toml. It reads config.toml but not the credentials.
func Source() QuotaSource {
	home := HomeDir()
	if home == "" {
		return QuotaSource{URL: defaultBaseURL + "/usages"}.classify()
	}
	config := filepath.Join(home, "config.toml")
	return QuotaSource{
		Credentials: filepath.Join(home, "credentials", "kimi-code.json"),
		Config:      config,
		URL:         strings.TrimRight(readBaseURL(config), "/") + "/usages",
		Snapshot:    filepath.Join(home, "statusline-quota.json"),
	}.classify()
}

// ReadLimits sends the signed-in access token stored under
// ~/.kimi-code/credentials/kimi-code.json (read-only) to endpoint, the URL of
// a Source the caller has checked, and parses the answer. It refuses an
// endpoint that is not HTTPS. The tray open and the Usage page's refresh
// button call this on demand, and only once the user has turned the query on
// in Settings and, for an address other than Kimi's own, confirmed it; the
// api package checks both.
func ReadLimits(ctx context.Context, endpoint string) ([]model.RateLimit, error) {
	if !(QuotaSource{URL: endpoint}).classify().HTTPS {
		return nil, ErrNotHTTPS
	}
	src := Source()
	if src.Credentials == "" {
		return nil, errors.New("locate Kimi Code home directory")
	}
	token, err := readAccessToken(src.Credentials)
	if err != nil {
		return nil, err
	}
	return fetchLimits(ctx, endpoint, token, defaultHTTPClient)
}

// fetchLimits sends GET endpoint (QuotaSource.URL) with the access token.
func fetchLimits(ctx context.Context, endpoint, token string, client *http.Client) ([]model.RateLimit, error) {
	if client == nil {
		client = http.DefaultClient
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("kimi usages request: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("kimi usages: HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxUsageBytes))
	if err != nil {
		return nil, fmt.Errorf("read kimi usages: %w", err)
	}
	return ParseLimits(body, time.Now().UnixMilli())
}

func readAccessToken(path string) (string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("read Kimi Code credentials: %w", err)
	}
	var cred struct {
		AccessToken string `json:"access_token"`
	}
	if err := json.Unmarshal(b, &cred); err != nil {
		return "", errors.New("invalid Kimi Code credentials JSON")
	}
	if cred.AccessToken == "" {
		return "", errors.New("Kimi Code access token is missing")
	}
	return cred.AccessToken, nil
}

// readBaseURL reads base_url from [providers."managed:kimi-code"] in
// config.toml, falling back to defaultBaseURL when missing.
func readBaseURL(path string) string {
	f, err := os.Open(path)
	if err != nil {
		return defaultBaseURL
	}
	defer f.Close()

	inProvider := false
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			section := strings.TrimSpace(line[1 : len(line)-1])
			inProvider = section == `providers."managed:kimi-code"` || section == `providers.'managed:kimi-code'`
			continue
		}
		if !inProvider {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok || strings.TrimSpace(k) != "base_url" {
			continue
		}
		v = strings.TrimSpace(v)
		if idx := strings.Index(v, " #"); idx >= 0 {
			v = strings.TrimSpace(v[:idx])
		}
		if unquoted, err := strconv.Unquote(v); err == nil && unquoted != "" {
			return unquoted
		}
		v = strings.Trim(v, `"'`)
		if v != "" {
			return v
		}
	}
	return defaultBaseURL
}

// ParseLimits parses Kimi Code's /coding/v1/usages response body into
// model.RateLimit rows for the 5-hour and 7-day quota windows.
func ParseLimits(b []byte, ts int64) ([]model.RateLimit, error) {
	var raw struct {
		Usages *struct {
			Limit5h *struct {
				UsedRatio *float64 `json:"used_ratio"`
				ResetTime string   `json:"reset_time"`
			} `json:"limit_5h"`
			Limit7d *struct {
				UsedRatio *float64 `json:"used_ratio"`
				ResetTime string   `json:"reset_time"`
			} `json:"limit_7d"`
		} `json:"usages"`
		Usage *struct {
			Limit     string `json:"limit"`
			Used      string `json:"used"`
			ResetTime string `json:"resetTime"`
		} `json:"usage"`
		Limits []struct {
			Window struct {
				Duration int64  `json:"duration"`
				TimeUnit string `json:"timeUnit"`
			} `json:"window"`
			Detail struct {
				Limit     string `json:"limit"`
				Used      string `json:"used"`
				ResetTime string `json:"resetTime"`
			} `json:"detail"`
		} `json:"limits"`
	}
	if err := json.Unmarshal(b, &raw); err != nil {
		return nil, errors.New("invalid Kimi Code usage response")
	}

	var out []model.RateLimit
	have5h, have7d := false, false
	if raw.Usages != nil {
		if w := raw.Usages.Limit5h; w != nil && w.UsedRatio != nil && !math.IsNaN(*w.UsedRatio) && *w.UsedRatio >= 0 {
			out = append(out, model.RateLimit{
				Agent:         model.AgentKimiCode,
				Name:          "limit_5h",
				TS:            ts,
				UsedPercent:   clampPct(*w.UsedRatio * 100),
				WindowMinutes: 300,
				ResetsAt:      parseRFC3339MS(w.ResetTime),
			})
			have5h = true
		}
		if w := raw.Usages.Limit7d; w != nil && w.UsedRatio != nil && !math.IsNaN(*w.UsedRatio) && *w.UsedRatio >= 0 {
			out = append(out, model.RateLimit{
				Agent:         model.AgentKimiCode,
				Name:          "limit_7d",
				TS:            ts,
				UsedPercent:   clampPct(*w.UsedRatio * 100),
				WindowMinutes: 10080,
				ResetsAt:      parseRFC3339MS(w.ResetTime),
			})
			have7d = true
		}
	}

	// Fallback to the integer summary fields if "usages" is omitted.
	if !have5h {
		for _, lim := range raw.Limits {
			mins := windowMinutes(lim.Window.Duration, lim.Window.TimeUnit)
			if mins <= 0 {
				continue
			}
			if pct, ok := ratioPct(lim.Detail.Used, lim.Detail.Limit); ok {
				name := fmt.Sprintf("limit_%dm", mins)
				if mins == 300 {
					name = "limit_5h"
				}
				out = append(out, model.RateLimit{
					Agent:         model.AgentKimiCode,
					Name:          name,
					TS:            ts,
					UsedPercent:   pct,
					WindowMinutes: mins,
					ResetsAt:      parseRFC3339MS(lim.Detail.ResetTime),
				})
				break
			}
		}
	}
	if !have7d && raw.Usage != nil {
		if pct, ok := ratioPct(raw.Usage.Used, raw.Usage.Limit); ok {
			out = append(out, model.RateLimit{
				Agent:         model.AgentKimiCode,
				Name:          "limit_7d",
				TS:            ts,
				UsedPercent:   pct,
				WindowMinutes: 10080,
				ResetsAt:      parseRFC3339MS(raw.Usage.ResetTime),
			})
		}
	}

	if len(out) == 0 {
		return nil, errors.New("Kimi Code returned no quota readings")
	}
	return out, nil
}

func clampPct(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 100 {
		return 100
	}
	return v
}

func parseRFC3339MS(s string) int64 {
	if s == "" {
		return 0
	}
	if t, err := time.Parse(time.RFC3339Nano, s); err == nil && t.UnixMilli() > 0 {
		return t.UnixMilli()
	}
	if t, err := time.Parse(time.RFC3339, s); err == nil && t.UnixMilli() > 0 {
		return t.UnixMilli()
	}
	return 0
}

func windowMinutes(duration int64, unit string) int64 {
	if duration <= 0 {
		return 0
	}
	switch unit {
	case "TIME_UNIT_MINUTE":
		return duration
	case "TIME_UNIT_HOUR":
		return duration * 60
	case "TIME_UNIT_DAY":
		return duration * 1440
	}
	return 0
}

func ratioPct(usedStr, limitStr string) (float64, bool) {
	used, err1 := strconv.ParseFloat(usedStr, 64)
	limit, err2 := strconv.ParseFloat(limitStr, 64)
	if err1 != nil || err2 != nil || limit <= 0 || used < 0 {
		return 0, false
	}
	return clampPct(used / limit * 100), true
}
