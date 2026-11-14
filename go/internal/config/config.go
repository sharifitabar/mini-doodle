// Package config reads the service settings from environment variables.
// The variable names match the Python service.
package config

import (
	"fmt"
	"net/url"
	"strconv"
	"strings"
)

const (
	defaultDBURL      = "postgresql://localhost:5432/minidoodle_go"
	defaultDBUser     = "minidoodle"
	defaultDBPassword = "minidoodle"
	defaultServerPort = 8082

	defaultSlotMaxDurationMinutes = 1440
)

// Settings holds the runtime configuration.
type Settings struct {
	DBURL                  string
	DBUser                 string
	DBPassword             string
	ServerPort             int
	SlotMaxDurationMinutes int
	SeedDemoData           bool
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

	return s, nil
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
