package domain_test

import (
	"testing"
	"time"

	"github.com/sharifitabar/mini-doodle/go/internal/domain"
)

var base = time.Date(2031, 1, 1, 9, 0, 0, 0, time.UTC)

func TestNewTimeRangeNormalizesToUTC(t *testing.T) {
	plusOne := time.FixedZone("plus-one", 3600)
	r := domain.NewTimeRange(time.Date(2031, 1, 1, 10, 0, 0, 0, plusOne), 30)

	if r.Start().Location() != time.UTC {
		t.Errorf("location = %v, want UTC", r.Start().Location())
	}
	if !r.Start().Equal(base) {
		t.Errorf("start = %v, want %v", r.Start(), base)
	}
}

func TestTimeRangeEnd(t *testing.T) {
	r := domain.NewTimeRange(base, 45)
	if want := base.Add(45 * time.Minute); !r.End().Equal(want) {
		t.Errorf("End = %v, want %v", r.End(), want)
	}
}

func TestTimeRangeOverlaps(t *testing.T) {
	r := domain.NewTimeRange(base, 30)
	cases := []struct {
		name  string
		other domain.TimeRange
		want  bool
	}{
		{"same range", domain.NewTimeRange(base, 30), true},
		{"starts inside", domain.NewTimeRange(base.Add(10*time.Minute), 30), true},
		{"ends inside", domain.NewTimeRange(base.Add(-10*time.Minute), 30), true},
		{"contains", domain.NewTimeRange(base.Add(-time.Hour), 180), true},
		{"adjacent after", domain.NewTimeRange(base.Add(30*time.Minute), 30), false},
		{"adjacent before", domain.NewTimeRange(base.Add(-30*time.Minute), 30), false},
		{"far apart", domain.NewTimeRange(base.Add(24*time.Hour), 30), false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := r.Overlaps(c.other); got != c.want {
				t.Errorf("Overlaps = %v, want %v", got, c.want)
			}
			if got := c.other.Overlaps(r); got != c.want {
				t.Errorf("reverse Overlaps = %v, want %v", got, c.want)
			}
		})
	}
}

func TestTimeRangeEqual(t *testing.T) {
	a := domain.NewTimeRange(base, 30)
	if !a.Equal(domain.NewTimeRange(base.In(time.FixedZone("x", 7200)), 30)) {
		t.Error("equal instants in different zones must be equal")
	}
	if a.Equal(domain.NewTimeRange(base, 31)) {
		t.Error("different durations must differ")
	}
}
