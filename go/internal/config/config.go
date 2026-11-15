// Package config reads the service settings from environment variables.
// The variable names match the Python service.
package config

import (
	"fmt"
	"log/slog"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	defaultDBURL      = "postgresql://localhost:5432/minidoodle_go"
	defaultDBUser     = "minidoodle"
	defaultDBPassword = "minidoodle"
	defaultServerPort = 8082

	defaultSlotMaxDurationMinutes = 1440

	// The outbox defaults equal the defaults of the Java service (app.outbox).
	defaultOutboxPollInterval    = 500 * time.Millisecond
	defaultOutboxBatchSize       = 50
	defaultOutboxMaxAttempts     = 5
	defaultOutboxCleanupInterval = time.Hour
	defaultOutboxRetention       = 7 * 24 * time.Hour
)

// Settings holds the runtime configuration.
type Settings struct {
	DBURL                  string
	DBUser                 string
	DBPassword             string
	ServerPort             int
	SlotMaxDurationMinutes int
	SeedDemoData           bool
	// LogLevel is the lowest level that the service writes. The payload of an event goes to the
	// log at the debug level only (specification 008, FR-010).
	LogLevel slog.Level

	OutboxPollInterval    time.Duration // the delay between two delivery cycles
	OutboxBatchSize       int           // the most events that one cycle reads
	OutboxMaxAttempts     int           // the failed attempts after which an event stays failed
	OutboxCleanupInterval time.Duration // the delay between two cleanup runs
	OutboxRetention       time.Duration // the time that published events stay
}

// Load reads the settings through getenv. An empty value selects the default.
func Load(getenv func(string) string) (Settings, error) {
	value := func(name, fallback string) string {
		if v := strings.TrimSpace(getenv(name)); v != "" {
			return v
		}
		return fallback
	}

	s := Settings{
		DBURL:      value("DB_URL", defaultDBURL),
		DBUser:     value("DB_USER", defaultDBUser),
		DBPassword: value("DB_PASSWORD", defaultDBPassword),
		ServerPort: defaultServerPort,

		SlotMaxDurationMinutes: defaultSlotMaxDurationMinutes,

		OutboxPollInterval:    defaultOutboxPollInterval,
		OutboxBatchSize:       defaultOutboxBatchSize,
		OutboxMaxAttempts:     defaultOutboxMaxAttempts,
		OutboxCleanupInterval: defaultOutboxCleanupInterval,
		OutboxRetention:       defaultOutboxRetention,
	}

	if raw := strings.TrimSpace(getenv("SERVER_PORT")); raw != "" {
		port, err := strconv.Atoi(raw)
		if err != nil || port < 1 || port > 65535 {
			return Settings{}, fmt.Errorf("SERVER_PORT must be a number from 1 to 65535, got %q", raw)
		}
		s.ServerPort = port
	}

	if raw := strings.TrimSpace(getenv("SLOT_MAX_DURATION_MINUTES")); raw != "" {
		minutes, err := strconv.Atoi(raw)
		if err != nil || minutes < 1 {
			return Settings{}, fmt.Errorf("SLOT_MAX_DURATION_MINUTES must be a positive number, got %q", raw)
		}
		s.SlotMaxDurationMinutes = minutes
	}

	if raw := strings.TrimSpace(getenv("APP_SEED_DEMO_DATA")); raw != "" {
		seed, err := strconv.ParseBool(raw)
		if err != nil {
			return Settings{}, fmt.Errorf("APP_SEED_DEMO_DATA must be true or false, got %q", raw)
		}
		s.SeedDemoData = seed
	}

	if raw := strings.TrimSpace(getenv("LOG_LEVEL")); raw != "" {
		if err := s.LogLevel.UnmarshalText([]byte(raw)); err != nil {
			return Settings{}, fmt.Errorf("LOG_LEVEL must be debug, info, warn, or error, got %q", raw)
		}
	}

	var err error
	if s.OutboxPollInterval, err = durationSetting(getenv, "OUTBOX_POLL_INTERVAL", s.OutboxPollInterval); err != nil {
		return Settings{}, err
	}
	if s.OutboxCleanupInterval, err = durationSetting(getenv, "OUTBOX_CLEANUP_INTERVAL", s.OutboxCleanupInterval); err != nil {
		return Settings{}, err
	}
	if s.OutboxRetention, err = durationSetting(getenv, "OUTBOX_RETENTION", s.OutboxRetention); err != nil {
		return Settings{}, err
	}
	if s.OutboxBatchSize, err = positiveIntSetting(getenv, "OUTBOX_BATCH_SIZE", s.OutboxBatchSize); err != nil {
		return Settings{}, err
	}
	if s.OutboxMaxAttempts, err = positiveIntSetting(getenv, "OUTBOX_MAX_ATTEMPTS", s.OutboxMaxAttempts); err != nil {
		return Settings{}, err
	}

	return s, nil
}

func positiveIntSetting(getenv func(string) string, name string, fallback int) (int, error) {
	raw := strings.TrimSpace(getenv(name))
	if raw == "" {
		return fallback, nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 1 {
		return 0, fmt.Errorf("%s must be a positive number, got %q", name, raw)
	}
	return n, nil
}

func durationSetting(getenv func(string) string, name string, fallback time.Duration) (time.Duration, error) {
	raw := strings.TrimSpace(getenv(name))
	if raw == "" {
		return fallback, nil
	}
	d, err := ParseDuration(raw)
	if err != nil {
		return 0, fmt.Errorf("%s: %w", name, err)
	}
	return d, nil
}

var durationPattern = regexp.MustCompile(`^(\d+(?:\.\d+)?)\s*(ms|s|m|h|d)$`)

var durationUnits = map[string]time.Duration{
	"ms": time.Millisecond,
	"s":  time.Second,
	"m":  time.Minute,
	"h":  time.Hour,
	"d":  24 * time.Hour,
}

// ParseDuration reads a duration such as 500ms, 30s, 5m, 1h, or 7d. The Java service and the
// Python service accept the same forms. The duration must be greater than zero.
func ParseDuration(text string) (time.Duration, error) {
	match := durationPattern.FindStringSubmatch(strings.TrimSpace(text))
	if match == nil {
		return 0, fmt.Errorf("invalid duration %q: use a number and a unit (ms, s, m, h, d), such as 500ms", text)
	}
	amount, err := strconv.ParseFloat(match[1], 64)
	if err != nil {
		return 0, fmt.Errorf("invalid duration %q: %w", text, err)
	}
	d := time.Duration(amount * float64(durationUnits[match[2]]))
	if d <= 0 {
		return 0, fmt.Errorf("invalid duration %q: it must be greater than zero", text)
	}
	return d, nil
}

// ConnString returns a PostgreSQL connection URL that includes the user and password.
// It accepts the JDBC form that the Java service uses and a plain URL.
func (s Settings) ConnString() (string, error) {
	raw := strings.TrimPrefix(s.DBURL, "jdbc:")
	u, err := url.Parse(raw)
	if err != nil {
		return "", fmt.Errorf("DB_URL is not a valid URL: %w", err)
	}
	if u.Scheme != "postgres" && u.Scheme != "postgresql" {
		return "", fmt.Errorf("DB_URL must use the postgresql scheme, got %q", u.Scheme)
	}
	u.User = url.UserPassword(s.DBUser, s.DBPassword)
	return u.String(), nil
}
