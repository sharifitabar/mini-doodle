package config_test

import (
	"testing"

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
