package config_test

import (
	"log/slog"
	"testing"
	"time"

	"github.com/sharifitabar/mini-doodle/go/internal/config"
)

func env(values map[string]string) func(string) string {
	return func(name string) string { return values[name] }
}

func TestLoadUsesDefaults(t *testing.T) {
	s, err := config.Load(env(nil))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if s.ServerPort != 8082 {
		t.Errorf("ServerPort = %d, want 8082", s.ServerPort)
	}
	if s.DBURL != "postgresql://localhost:5432/minidoodle_go" {
		t.Errorf("DBURL = %q", s.DBURL)
	}
}

func TestLoadReadsEnvironment(t *testing.T) {
	s, err := config.Load(env(map[string]string{
		"DB_URL": "postgresql://db:5432/x", "DB_USER": "u", "DB_PASSWORD": "p", "SERVER_PORT": "9000",
	}))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if s.DBURL != "postgresql://db:5432/x" || s.DBUser != "u" || s.DBPassword != "p" || s.ServerPort != 9000 {
		t.Errorf("unexpected settings: %+v", s)
	}
}

func TestLoadReadsSlotAndSeedSettings(t *testing.T) {
	s, err := config.Load(env(map[string]string{"SLOT_MAX_DURATION_MINUTES": "60", "APP_SEED_DEMO_DATA": "true"}))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if s.SlotMaxDurationMinutes != 60 || !s.SeedDemoData {
		t.Errorf("unexpected settings: %+v", s)
	}

	defaults, err := config.Load(env(nil))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if defaults.SlotMaxDurationMinutes != 1440 || defaults.SeedDemoData {
		t.Errorf("unexpected defaults: %+v", defaults)
	}
}

func TestLoadRejectsInvalidSlotAndSeedSettings(t *testing.T) {
	for name, value := range map[string]string{
		"SLOT_MAX_DURATION_MINUTES": "0", "APP_SEED_DEMO_DATA": "maybe",
	} {
		if _, err := config.Load(env(map[string]string{name: value})); err == nil {
			t.Errorf("%s=%q: want an error", name, value)
		}
	}
	if _, err := config.Load(env(map[string]string{"SLOT_MAX_DURATION_MINUTES": "abc"})); err == nil {
		t.Error("SLOT_MAX_DURATION_MINUTES=abc: want an error")
	}
}

func TestLoadUsesTheOutboxDefaultsOfTheJavaService(t *testing.T) {
	s, err := config.Load(env(nil))
	if err != nil {
		t.Fatal(err)
	}
	if s.OutboxPollInterval != 500*time.Millisecond || s.OutboxBatchSize != 50 || s.OutboxMaxAttempts != 5 ||
		s.OutboxCleanupInterval != time.Hour || s.OutboxRetention != 7*24*time.Hour {
		t.Errorf("unexpected outbox defaults: %+v", s)
	}
}

func TestLoadReadsTheOutboxSettings(t *testing.T) {
	s, err := config.Load(env(map[string]string{
		"OUTBOX_POLL_INTERVAL": "100ms", "OUTBOX_BATCH_SIZE": "7", "OUTBOX_MAX_ATTEMPTS": "3",
		"OUTBOX_CLEANUP_INTERVAL": "30m", "OUTBOX_RETENTION": "2d",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if s.OutboxPollInterval != 100*time.Millisecond || s.OutboxBatchSize != 7 || s.OutboxMaxAttempts != 3 ||
		s.OutboxCleanupInterval != 30*time.Minute || s.OutboxRetention != 48*time.Hour {
		t.Errorf("unexpected settings: %+v", s)
	}
}

func TestLoadRejectsInvalidOutboxSettings(t *testing.T) {
	for name, value := range map[string]string{
		"OUTBOX_POLL_INTERVAL": "soon", "OUTBOX_CLEANUP_INTERVAL": "0s", "OUTBOX_RETENTION": "-1d",
		"OUTBOX_BATCH_SIZE": "0", "OUTBOX_MAX_ATTEMPTS": "many",
	} {
		if _, err := config.Load(env(map[string]string{name: value})); err == nil {
			t.Errorf("%s=%q: want an error", name, value)
		}
	}
}

func TestLoadReadsTheLogLevel(t *testing.T) {
	defaults, err := config.Load(env(nil))
	if err != nil || defaults.LogLevel != slog.LevelInfo {
		t.Fatalf("default level = %v, %v, want INFO", defaults.LogLevel, err)
	}
	for text, want := range map[string]slog.Level{
		"debug": slog.LevelDebug, "INFO": slog.LevelInfo, "warn": slog.LevelWarn, "error": slog.LevelError,
	} {
		s, err := config.Load(env(map[string]string{"LOG_LEVEL": text}))
		if err != nil || s.LogLevel != want {
			t.Errorf("LOG_LEVEL=%s: %v, %v, want %v", text, s.LogLevel, err, want)
		}
	}
	if _, err := config.Load(env(map[string]string{"LOG_LEVEL": "loud"})); err == nil {
		t.Error("LOG_LEVEL=loud: want an error")
	}
}

func TestParseDuration(t *testing.T) {
	for text, want := range map[string]time.Duration{
		"500ms": 500 * time.Millisecond, "30s": 30 * time.Second, "5m": 5 * time.Minute,
		"1h": time.Hour, "7d": 7 * 24 * time.Hour, "1.5s": 1500 * time.Millisecond, " 2h ": 2 * time.Hour,
		"500 ms": 500 * time.Millisecond,
	} {
		got, err := config.ParseDuration(text)
		if err != nil || got != want {
			t.Errorf("ParseDuration(%q) = %v, %v, want %v", text, got, err, want)
		}
	}
	for _, text := range []string{"", "10", "ms", "5x", "-5s", "0ms", "1 week", "5s5m"} {
		if _, err := config.ParseDuration(text); err == nil {
			t.Errorf("ParseDuration(%q): want an error", text)
		}
	}
}

func TestLoadRejectsInvalidPort(t *testing.T) {
	for _, port := range []string{"abc", "0", "70000", "-1"} {
		if _, err := config.Load(env(map[string]string{"SERVER_PORT": port})); err == nil {
			t.Errorf("SERVER_PORT=%q: want an error", port)
		}
	}
}

func TestConnStringAddsCredentials(t *testing.T) {
	s := config.Settings{DBURL: "postgresql://db:5432/minidoodle_go", DBUser: "u", DBPassword: "p@ss"}
	got, err := s.ConnString()
	if err != nil {
		t.Fatalf("ConnString: %v", err)
	}
	want := "postgresql://u:p%40ss@db:5432/minidoodle_go"
	if got != want {
		t.Errorf("ConnString = %q, want %q", got, want)
	}
}

func TestConnStringAcceptsJDBCForm(t *testing.T) {
	s := config.Settings{DBURL: "jdbc:postgresql://db:5432/minidoodle", DBUser: "u", DBPassword: "p"}
	got, err := s.ConnString()
	if err != nil {
		t.Fatalf("ConnString: %v", err)
	}
	if got != "postgresql://u:p@db:5432/minidoodle" {
		t.Errorf("ConnString = %q", got)
	}
}

func TestConnStringRejectsOtherSchemes(t *testing.T) {
	s := config.Settings{DBURL: "mysql://db:3306/x"}
	if _, err := s.ConnString(); err == nil {
		t.Error("want an error for a non-PostgreSQL scheme")
	}
}
