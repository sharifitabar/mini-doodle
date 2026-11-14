// Package architecture holds the tests that enforce the package dependency rules (FR-012).
package architecture

import (
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
)

const modulePath = "github.com/sharifitabar/mini-doodle/go"

// rule decides whether a package may import an import path.
type rule struct {
	name    string
	allowed func(importPath string) bool
}

func isStandardLibrary(path string) bool {
	first, _, _ := strings.Cut(path, "/")
	return !strings.Contains(first, ".")
}

// domainRule: the domain imports the standard library, uuid, and itself only.
var domainRule = rule{
	name: "domain imports only the standard library and github.com/google/uuid",
	allowed: func(path string) bool {
		return isStandardLibrary(path) ||
			path == "github.com/google/uuid" ||
			strings.HasPrefix(path, modulePath+"/internal/domain")
	},
}

// applicationRule: the application imports no adapter package and no pgx.
var applicationRule = rule{
	name: "application imports no adapter package and no pgx",
	allowed: func(path string) bool {
		return !strings.HasPrefix(path, modulePath+"/internal/adapter") &&
			!strings.HasPrefix(path, "github.com/jackc/pgx")
	},
}

// importsOf returns the import paths of one Go source file.
func importsOf(t *testing.T, filename string, src any) []string {
	t.Helper()
	file, err := parser.ParseFile(token.NewFileSet(), filename, src, parser.ImportsOnly)
	if err != nil {
		t.Fatalf("parse %s: %v", filename, err)
	}
	var paths []string
	for _, spec := range file.Imports {
		path, err := strconv.Unquote(spec.Path.Value)
		if err != nil {
			t.Fatalf("%s: bad import %s", filename, spec.Path.Value)
		}
		paths = append(paths, path)
	}
	return paths
}

// violations lists the imports in a source file that the rule forbids.
func violations(t *testing.T, r rule, filename string, src any) []string {
	t.Helper()
	var bad []string
	for _, path := range importsOf(t, filename, src) {
		if !r.allowed(path) {
			bad = append(bad, path)
		}
	}
	return bad
}

// packageFiles returns the non-test Go files under dir.
func packageFiles(t *testing.T, dir string) []string {
	t.Helper()
	var files []string
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() && strings.HasSuffix(path, ".go") && !strings.HasSuffix(path, "_test.go") {
			files = append(files, path)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk %s: %v", dir, err)
	}
	sort.Strings(files)
	return files
}

func checkPackage(t *testing.T, dir string, r rule) {
	t.Helper()
	files := packageFiles(t, dir)
	if len(files) == 0 {
		t.Fatalf("no Go files under %s: the rule would pass without a check", dir)
	}
	for _, file := range files {
		if bad := violations(t, r, file, nil); len(bad) > 0 {
			t.Errorf("%s breaks the rule %q: %v", file, r.name, bad)
		}
	}
}

func TestDomainFollowsItsRule(t *testing.T) {
	checkPackage(t, "../domain", domainRule)
}

func TestApplicationFollowsItsRule(t *testing.T) {
	checkPackage(t, "../application", applicationRule)
}

// The rules must detect a real violation. Without this test, a broken rule would pass.
func TestRulesDetectViolations(t *testing.T) {
	cases := []struct {
		name    string
		rule    rule
		source  string
		wantBad []string
	}{
		{"domain imports pgx", domainRule,
			"package domain\nimport _ \"github.com/jackc/pgx/v5\"", []string{"github.com/jackc/pgx/v5"}},
		{"domain imports an adapter", domainRule,
			"package domain\nimport _ \"" + modulePath + "/internal/adapter/postgres\"",
			[]string{modulePath + "/internal/adapter/postgres"}},
		{"domain imports a web framework", domainRule,
			"package domain\nimport _ \"github.com/gin-gonic/gin\"", []string{"github.com/gin-gonic/gin"}},
		{"domain imports allowed packages", domainRule,
			"package domain\nimport (\n\"time\"\n\"net/http\"\n\"github.com/google/uuid\"\n)", nil},
		{"application imports an adapter", applicationRule,
			"package application\nimport _ \"" + modulePath + "/internal/adapter/http\"",
			[]string{modulePath + "/internal/adapter/http"}},
		{"application imports pgx", applicationRule,
			"package application\nimport _ \"github.com/jackc/pgx/v5/pgxpool\"",
			[]string{"github.com/jackc/pgx/v5/pgxpool"}},
		{"application imports the domain", applicationRule,
			"package application\nimport _ \"" + modulePath + "/internal/domain\"", nil},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := violations(t, c.rule, "case.go", c.source)
			if strings.Join(got, ",") != strings.Join(c.wantBad, ",") {
				t.Errorf("violations = %v, want %v", got, c.wantBad)
			}
		})
	}
}

// The test must run from the architecture package directory.
func TestWorkingDirectoryIsArchitecturePackage(t *testing.T) {
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Base(wd) != "architecture" {
		t.Fatalf("working directory = %s", wd)
	}
}
