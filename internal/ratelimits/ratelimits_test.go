package ratelimits

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestWindowTextInEachView(t *testing.T) {
	now := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
	// 2h10m of the 5 hours gone, 42% used: 43% of the time, so one point under pace.
	window := Window{"5h", 5 * time.Hour, 42, now.Add(2*time.Hour + 50*time.Minute)}
	for view, want := range map[string]string{"window": "42%/2h10m@5h", "percent": "42/43@5h", "delta": "+1@5h", "clock": "42%/2:10@5h"} {
		if got := window.Text(view, now); got != want {
			t.Errorf("%s: got %q, want %q", view, got, want)
		}
	}
	onPace := Window{"5h", 5 * time.Hour, 50, now.Add(150 * time.Minute)}
	if got := onPace.Text("delta", now); got != "0@5h" {
		t.Errorf("on pace: got %q", got)
	}
	ahead := Window{"7d", 7 * 24 * time.Hour, 60, now.Add(4 * 24 * time.Hour)}
	if got := ahead.Text("window", now); got != "60%/3d@7d" {
		t.Errorf("days: got %q", got)
	}
	if got := (Window{"7d", 7 * 24 * time.Hour, 16, now.Add(4*24*time.Hour + 20*time.Hour)}).Text("clock", now); got != "16%/2:04@7d" {
		t.Errorf("days and hours: got %q", got)
	}
	if got := ahead.Text("delta", now); got != "-17@7d" {
		t.Errorf("ahead: got %q", got)
	}
}

func TestLongerWindowsShowOnlyOnceTenPointsAheadOfTheirTime(t *testing.T) {
	now := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
	fiveHour := Window{"5h", 5 * time.Hour, 5, now.Add(time.Hour)}
	// Half the week gone: 59% used is 9 points ahead, 60% is 10.
	nineAhead := Window{"7d", 7 * 24 * time.Hour, 59, now.Add(84 * time.Hour)}
	tenAhead := Window{"7d", 7 * 24 * time.Hour, 60, now.Add(84 * time.Hour)}
	if shown := WindowsToShow([]Window{fiveHour, nineAhead}, now); len(shown) != 1 || shown[0].Name != "5h" {
		t.Errorf("9 ahead: %v", shown)
	}
	if shown := WindowsToShow([]Window{fiveHour, tenAhead}, now); len(shown) != 2 {
		t.Errorf("10 ahead: %v", shown)
	}
}

func TestSevenDayWindowShowsAlwaysWithNoFiveHourWindow(t *testing.T) {
	now := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
	behind := Window{"7d", 7 * 24 * time.Hour, 1, now.Add(84 * time.Hour)}
	if shown := WindowsToShow([]Window{behind}, now); len(shown) != 1 || shown[0].Name != "7d" {
		t.Errorf("shown: %v", shown)
	}
}

func TestSavedRateLimitsReadBackAndNoFolderIsMade(t *testing.T) {
	stateDir := t.TempDir()
	t.Setenv("XDG_STATE_HOME", stateDir)
	folder := filepath.Join(stateDir, "pitwall", "some-project", "zz-test-session")
	os.MkdirAll(folder, 0o755)
	now := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
	input := `{"session_id":"zz-test-session","model":{},"rate_limits":{"five_hour":{"used_percentage":34,"resets_at":1796993400},"seven_day":{"used_percentage":10,"resets_at":1797530400}}}`
	if err := SaveRateLimits([]byte(input), now); err != nil {
		t.Fatal(err)
	}
	reading, ok := ReadClaudeRateLimits(filepath.Join(folder, FileName))
	if !ok || !reading.ReadAt.Equal(now) || len(reading.Windows) != 2 {
		t.Fatalf("got %+v", reading)
	}
	if w := reading.Windows[0]; w.Name != "5h" || w.UsedPercent != 34 || w.ResetsAt.Unix() != 1796993400 {
		t.Errorf("5h: %+v", w)
	}
	// A session without a folder gets none made for it.
	SaveRateLimits([]byte(strings.ReplaceAll(input, "zz-test-session", "zz-test-other")), now)
	if _, err := os.Stat(filepath.Join(stateDir, "pitwall", "some-project", "zz-test-other")); err == nil {
		t.Error("made a folder for a session that had none")
	}
}

func TestKimiQuotasComeFromItsUsageEndpointWithItsStoredToken(t *testing.T) {
	const token = "zz-test-token"
	var gotAuthorization string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/coding/v1/usages" {
			http.NotFound(w, r)
			return
		}
		gotAuthorization = r.Header.Get("Authorization")
		w.Write([]byte(`{"usages":{"limit_5h":{"used_ratio":0.42,"reset_time":"2026-12-11T14:50:00Z"},` +
			`"limit_7d":{"used_ratio":"0.18","reset_time":"2026-12-15T12:00:00Z"},` +
			`"limit_month_total":{"used_ratio":0.09,"reset_time":"2027-01-01T00:00:00Z"}}}`))
	}))
	defer server.Close()
	kimiDir := t.TempDir()
	os.WriteFile(filepath.Join(kimiDir, "config.toml"), []byte(`[providers."managed:kimi-code"]
type = "kimi"
base_url = "`+server.URL+`/coding/v1"

[providers."managed:kimi-code".oauth]
storage = "file"
key = "oauth/kimi-code-env-zztest"

[services.moonshot_search.oauth]
key = "oauth/something-else"
`), 0o600)
	os.MkdirAll(filepath.Join(kimiDir, "credentials"), 0o700)
	os.WriteFile(filepath.Join(kimiDir, "credentials", "kimi-code-env-zztest.json"), []byte(`{"access_token":"`+token+`","refresh_token":"zz-test-refresh"}`), 0o600)
	t.Setenv("KIMI_CODE_BASE_URL", "")
	now := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)

	reading, ok := FetchKimi(server.Client(), kimiDir, now)
	if !ok || gotAuthorization != "Bearer "+token {
		t.Fatalf("ok %v, Authorization %q", ok, gotAuthorization)
	}
	if len(reading.Windows) != 3 || reading.Windows[0].Text("window", now) != "42%/2h10m@5h" || reading.Windows[1].UsedPercent != 18 {
		t.Fatalf("got %+v", reading.Windows)
	}
	if month := reading.Windows[2]; month.Name != "1mo" || month.Length != 31*24*time.Hour {
		t.Errorf("month: %+v", month)
	}

	os.Remove(filepath.Join(kimiDir, "credentials", "kimi-code-env-zztest.json"))
	if _, ok := FetchKimi(server.Client(), kimiDir, now); ok {
		t.Error("read quotas with no token")
	}
}

func TestKimiRejectedTokenGivesNoReading(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "expired", http.StatusUnauthorized)
	}))
	defer server.Close()
	kimiDir := t.TempDir()
	os.MkdirAll(filepath.Join(kimiDir, "credentials"), 0o700)
	os.WriteFile(filepath.Join(kimiDir, "credentials", "kimi-code.json"), []byte(`{"access_token":"zz-test-token"}`), 0o600)
	t.Setenv("KIMI_CODE_BASE_URL", server.URL)
	if _, ok := FetchKimi(server.Client(), kimiDir, time.Now()); ok {
		t.Error("a refused call read as quotas")
	}
}

func TestKimiQuotasForPiUsePisSignInAndTheBaseURLItsModelsJSONGives(t *testing.T) {
	var gotAuthorization string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/coding/v1/usages" {
			http.NotFound(w, r)
			return
		}
		gotAuthorization = r.Header.Get("Authorization")
		w.Write([]byte(`{"usages":{"limit_5h":{"used_ratio":0.5,"reset_time":"2026-12-11T14:50:00Z"}}}`))
	}))
	defer server.Close()
	piDir := t.TempDir()
	os.WriteFile(filepath.Join(piDir, "models.json"), []byte(`{"providers":{"kimi-coding":{"baseUrl":"`+server.URL+`/coding/v1"}}}`), 0o600)
	os.WriteFile(filepath.Join(piDir, "auth.json"), []byte(`{"kimi-coding":{"type":"oauth","access":"zz-test-pi-token","refresh":"r","expires":1}}`), 0o600)
	now := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
	if reading, ok := FetchKimiForPi(server.Client(), piDir, now); !ok || gotAuthorization != "Bearer zz-test-pi-token" || reading.Windows[0].UsedPercent != 50 {
		t.Fatalf("ok %v, Authorization %q, %+v", ok, gotAuthorization, reading)
	}
	os.WriteFile(filepath.Join(piDir, "auth.json"), []byte(`{"kimi-coding":{"type":"api_key","key":"!pass show kimi"}}`), 0o600)
	if _, ok := FetchKimiForPi(server.Client(), piDir, now); ok {
		t.Error("a key given as a command was sent as the token")
	}
}
