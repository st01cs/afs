package main

import (
	"strings"
	"testing"
	"time"
)

func TestConfigDefaults(t *testing.T) {
	env := map[string]string{"AFS_TOKEN": "secret"}
	got, err := loadConfig(func(k string) string { return env[k] })
	want := Config{Addr: ":8080", BaseURL: "http://localhost:8080", Token: "secret", DataDir: "./data", MaxFileSize: 300_000_000, MaxStorage: 10_000_000_000, MaxFiles: 10000, DefaultTTL: 24 * time.Hour, MaxTTL: 168 * time.Hour}
	if err != nil || got != want {
		t.Fatalf("unexpected defaults: %+v, %v", got, err)
	}
}

func TestAnonymousConfig(t *testing.T) {
	env := map[string]string{"AFS_ALLOW_ANONYMOUS": "true", "AFS_ADDR": "localhost:9000", "AFS_BASE_URL": "https://afs.example/", "AFS_DATA_DIR": "/data", "AFS_MAX_FILE_SIZE": "2KB", "AFS_MAX_STORAGE": "3MB", "AFS_MAX_FILES": "5", "AFS_DEFAULT_TTL": "15m", "AFS_MAX_TTL": "2d"}
	got, err := loadConfig(func(k string) string { return env[k] })
	want := Config{Anonymous: true, Addr: "localhost:9000", BaseURL: "https://afs.example", DataDir: "/data", MaxFileSize: 2000, MaxStorage: 3_000_000, MaxFiles: 5, DefaultTTL: 15 * time.Minute, MaxTTL: 48 * time.Hour}
	if err != nil || got != want {
		t.Fatalf("unexpected overrides: %+v, %v", got, err)
	}
}

func TestInvalidConfig(t *testing.T) {
	for _, tc := range []struct{ key, value string }{
		{"AFS_TOKEN", ""}, {"AFS_TOKEN", " "}, {"AFS_ALLOW_ANONYMOUS", "yes"}, {"AFS_ADDR", "oops"},
		{"AFS_BASE_URL", "relative"}, {"AFS_BASE_URL", "ftp://example.org"}, {"AFS_BASE_URL", "https://secret@example.org"}, {"AFS_BASE_URL", "https://example.org?secret"}, {"AFS_BASE_URL", "http://:80"},
		{"AFS_MAX_FILE_SIZE", "-1MB"}, {"AFS_MAX_STORAGE", "0GB"}, {"AFS_MAX_STORAGE", "99999999999GB"}, {"AFS_MAX_FILES", "0"}, {"AFS_DEFAULT_TTL", "8d"}, {"AFS_MAX_TTL", "1m30s"},
	} {
		env := map[string]string{"AFS_TOKEN": "secret"}
		env[tc.key] = tc.value
		if _, err := loadConfig(func(k string) string { return env[k] }); err == nil || strings.Contains(err.Error(), "secret") {
			t.Errorf("%s=%q: expected safe rejection, got %v", tc.key, tc.value, err)
		}
	}
}

func TestTTLGrammar(t *testing.T) {
	for input, want := range map[string]time.Duration{"1s": time.Second, "5m": 5 * time.Minute, "24h": 24 * time.Hour, "7d": 168 * time.Hour, "9223372036s": 9223372036 * time.Second} {
		if got, err := parseTTL(input); err != nil || got != want {
			t.Errorf("%q: got %v, %v", input, got, err)
		}
	}
	for _, input := range []string{"", "1", "s", "0s", "+1h", "-1s", "1.5h", "1h30m", "1H", " 2s", "9223372037s", "999999999999999999999d"} {
		if _, err := parseTTL(input); err == nil {
			t.Errorf("accepted %q", input)
		}
	}
}
