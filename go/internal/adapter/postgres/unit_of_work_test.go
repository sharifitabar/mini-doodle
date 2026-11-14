package postgres

import (
	"errors"
	"fmt"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/sharifitabar/mini-doodle/go/internal/domain"
)

func TestMapContention(t *testing.T) {
	cases := []struct {
		name     string
		err      error
		wantKind domain.Kind
		wantMap  bool
	}{
		{"deadlock", &pgconn.PgError{Code: "40P01"}, domain.KindSlotContention, true},
		{"serialization failure", &pgconn.PgError{Code: "40001"}, domain.KindSlotContention, true},
		{"wrapped deadlock", fmt.Errorf("commit: %w", &pgconn.PgError{Code: "40P01"}), domain.KindSlotContention, true},
		{"exclusion violation", &pgconn.PgError{Code: "23P01"}, 0, false},
		{"plain error", errors.New("boom"), 0, false},
		{"domain error stays", domain.NewError(domain.KindSlotOverlap, "overlap"), domain.KindSlotOverlap, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := mapContention(c.err)
			kind, isDomain := domain.KindOf(got)
			if isDomain != c.wantMap || kind != c.wantKind {
				t.Errorf("kind = %v (domain %v), want %v (domain %v)", kind, isDomain, c.wantKind, c.wantMap)
			}
		})
	}
}

func TestMapContentionKeepsCause(t *testing.T) {
	cause := &pgconn.PgError{Code: "40P01"}
	if !errors.Is(mapContention(cause), cause) {
		t.Error("the PostgreSQL error must stay reachable")
	}
}

func TestMapContentionKeepsPlainErrorIdentity(t *testing.T) {
	plain := errors.New("boom")
	got := mapContention(plain)
	if !errors.Is(got, plain) {
		t.Error("an unrelated error must pass through unchanged")
	}
	if _, isDomain := domain.KindOf(got); isDomain {
		t.Error("an unrelated error must not become a domain error")
	}
}
