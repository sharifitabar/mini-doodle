package postgres

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"sort"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/testcontainers/testcontainers-go"
	tcpostgres "github.com/testcontainers/testcontainers-go/modules/postgres"
	"github.com/testcontainers/testcontainers-go/wait"
)

// javaMigrations is the folder of the Java service, relative to this package.
const javaMigrations = "../../../../src/main/resources/db/migration"

func fileNames(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read %s: %v", dir, err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	sort.Strings(names)
	return names
}

// The Go copies must stay byte-identical to the Java files (ADR 0004).
func TestMigrationCopiesEqualJavaFiles(t *testing.T) {
	copies := fileNames(t, "migrations")
	originals := fileNames(t, javaMigrations)

	if len(copies) != len(originals) {
		t.Fatalf("copies %v differ from Java files %v: run `make sync-migrations`", copies, originals)
	}
	for i, name := range originals {
		if copies[i] != name {
			t.Fatalf("copies %v differ from Java files %v: run `make sync-migrations`", copies, originals)
		}
		want, err := os.ReadFile(filepath.Join(javaMigrations, name))
		if err != nil {
			t.Fatal(err)
		}
		got, err := os.ReadFile(filepath.Join("migrations", name))
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got, want) {
			t.Errorf("%s differs from the Java file: run `make sync-migrations`", name)
		}
	}
}

func TestLoadMigrationsOrdersByVersion(t *testing.T) {
	migrations, err := loadMigrations(migrationFiles)
	if err != nil {
		t.Fatalf("loadMigrations: %v", err)
	}
	if len(migrations) == 0 {
		t.Fatal("no migrations loaded")
	}
	for i := 1; i < len(migrations); i++ {
		if migrations[i-1].Version >= migrations[i].Version {
			t.Errorf("migrations not ordered: %d before %d", migrations[i-1].Version, migrations[i].Version)
		}
	}
}

func startPostgres(t *testing.T) string {
	t.Helper()
	if testing.Short() {
		t.Skip("needs Docker")
	}
	ctx := context.Background()
	container, err := tcpostgres.Run(ctx, "postgres:16",
		tcpostgres.WithDatabase("minidoodle_go"),
		tcpostgres.WithUsername("minidoodle"),
		tcpostgres.WithPassword("minidoodle"),
		testcontainers.WithWaitStrategy(
			wait.ForLog("database system is ready to accept connections").WithOccurrence(2)),
	)
	if err != nil {
		t.Fatalf("start PostgreSQL: %v", err)
	}
	t.Cleanup(func() { _ = testcontainers.TerminateContainer(container) })

	conn, err := container.ConnectionString(ctx, "sslmode=disable")
	if err != nil {
		t.Fatalf("connection string: %v", err)
	}
	return conn
}

func TestMigrateCreatesSchemaAndIsIdempotent(t *testing.T) {
	ctx := context.Background()
	conn := startPostgres(t)
	want, err := loadMigrations(migrationFiles)
	if err != nil {
		t.Fatal(err)
	}

	applied, err := Migrate(ctx, conn)
	if err != nil {
		t.Fatalf("first Migrate: %v", err)
	}
	if applied != len(want) {
		t.Errorf("first run applied %d migrations, want %d", applied, len(want))
	}

	again, err := Migrate(ctx, conn)
	if err != nil {
		t.Fatalf("second Migrate: %v", err)
	}
	if again != 0 {
		t.Errorf("second run applied %d migrations, want 0", again)
	}

	pool, err := pgxpool.New(ctx, conn)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	for _, table := range []string{"users", "calendars", "time_slots", "meetings", "meeting_participants", "outbox_events"} {
		var exists bool
		if err := pool.QueryRow(ctx, "SELECT to_regclass($1) IS NOT NULL", "public."+table).Scan(&exists); err != nil {
			t.Fatalf("look up %s: %v", table, err)
		}
		if !exists {
			t.Errorf("table %s does not exist after the migrations", table)
		}
	}
}
