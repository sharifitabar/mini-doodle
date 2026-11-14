package domain_test

import (
	"math/rand"
	"testing"
	"time"

	"github.com/sharifitabar/mini-doodle/go/internal/domain"
)

// The frame runs 10 hours from base. at(h) is h hours after base.
func at(hours float64) time.Time {
	return base.Add(time.Duration(hours * float64(time.Hour)))
}

func frameOf(t *testing.T, startHours, endHours float64) domain.TimeFrame {
	t.Helper()
	frame, err := domain.NewTimeFrame(at(startHours), at(endHours))
	if err != nil {
		t.Fatalf("NewTimeFrame: %v", err)
	}
	return frame
}

func occupancy(startHours, hours float64, busy bool) domain.Occupancy {
	return domain.Occupancy{
		TimeRange: domain.NewTimeRange(at(startHours), int(hours*60+0.5)),
		Busy:      busy,
	}
}

type want struct {
	start, end float64
	kind       domain.IntervalKind
}

func assertIntervals(t *testing.T, got []domain.Interval, wants []want) {
	t.Helper()
	if len(got) != len(wants) {
		t.Fatalf("got %d intervals %v, want %d", len(got), got, len(wants))
	}
	for i, w := range wants {
		if !got[i].Start.Equal(at(w.start)) || !got[i].End.Equal(at(w.end)) || got[i].Kind != w.kind {
			t.Errorf("interval %d = %v..%v %s, want %v..%v %s", i, got[i].Start, got[i].End, got[i].Kind,
				at(w.start), at(w.end), w.kind)
		}
	}
}

func TestEmptyFrameIsOneUnallocatedInterval(t *testing.T) {
	frame := frameOf(t, 0, 10)

	assertIntervals(t, domain.Calculate(frame, nil), []want{{0, 10, domain.IntervalUnallocated}})
}

func TestTouchingFreeSlotsMergeIntoOneWindow(t *testing.T) {
	frame := frameOf(t, 0, 10)

	got := domain.Calculate(frame, []domain.Occupancy{occupancy(1, 1, false), occupancy(2, 1, false)})

	assertIntervals(t, got, []want{
		{0, 1, domain.IntervalUnallocated}, {1, 3, domain.IntervalFree}, {3, 10, domain.IntervalUnallocated},
	})
}

func TestTouchingBusySlotsMergeToo(t *testing.T) {
	got := domain.Calculate(frameOf(t, 0, 10), []domain.Occupancy{occupancy(1, 1, true), occupancy(2, 1, true)})

	assertIntervals(t, got, []want{
		{0, 1, domain.IntervalUnallocated}, {1, 3, domain.IntervalBusy}, {3, 10, domain.IntervalUnallocated},
	})
}

func TestFreeAndBusyTimeStaySeparate(t *testing.T) {
	got := domain.Calculate(frameOf(t, 0, 10), []domain.Occupancy{occupancy(0, 1, false), occupancy(1, 1, true)})

	assertIntervals(t, got, []want{
		{0, 1, domain.IntervalFree}, {1, 2, domain.IntervalBusy}, {2, 10, domain.IntervalUnallocated},
	})
}

func TestSlotsAreClippedToTheFrame(t *testing.T) {
	got := domain.Calculate(frameOf(t, 0, 10), []domain.Occupancy{occupancy(-2, 3, false), occupancy(9, 4, false)})

	assertIntervals(t, got, []want{
		{0, 1, domain.IntervalFree}, {1, 9, domain.IntervalUnallocated}, {9, 10, domain.IntervalFree},
	})
}

func TestUnorderedInputGivesOrderedOutput(t *testing.T) {
	got := domain.Calculate(frameOf(t, 0, 10), []domain.Occupancy{occupancy(6, 1, true), occupancy(1, 1, false)})

	assertIntervals(t, got, []want{
		{0, 1, domain.IntervalUnallocated}, {1, 2, domain.IntervalFree}, {2, 6, domain.IntervalUnallocated},
		{6, 7, domain.IntervalBusy}, {7, 10, domain.IntervalUnallocated},
	})
}

func TestSlotOutsideTheFrameIsIgnored(t *testing.T) {
	frame := frameOf(t, 0, 10)

	got := domain.Calculate(frame, []domain.Occupancy{occupancy(20, 1, false), occupancy(-5, 5, true)})

	assertIntervals(t, got, []want{{0, 10, domain.IntervalUnallocated}})
}

func TestSlotThatFillsTheFrameLeavesNoUnallocatedTime(t *testing.T) {
	got := domain.Calculate(frameOf(t, 1, 2), []domain.Occupancy{occupancy(0, 4, true)})

	assertIntervals(t, got, []want{{1, 2, domain.IntervalBusy}})
}

func TestNewTimeFrameRules(t *testing.T) {
	start := at(0)

	for name, end := range map[string]time.Time{
		"equal bounds":    start,
		"inverted bounds": start.Add(-time.Hour),
		"over 31 days":    start.Add(domain.MaxFrameSpan + time.Second),
	} {
		t.Run(name, func(t *testing.T) {
			_, err := domain.NewTimeFrame(start, end)
			wantKind(t, err, domain.KindInvalidTimeFrame)
		})
	}

	if _, err := domain.NewTimeFrame(start, start.Add(domain.MaxFrameSpan)); err != nil {
		t.Errorf("exactly 31 days must be accepted: %v", err)
	}
	if _, err := domain.NewTimeFrame(start, start.Add(time.Microsecond)); err != nil {
		t.Errorf("a one-microsecond frame is valid: %v", err)
	}
	// The bounds are truncated to microseconds first, so this frame is empty.
	_, err := domain.NewTimeFrame(start, start.Add(time.Nanosecond))
	wantKind(t, err, domain.KindInvalidTimeFrame)
}

func TestNewTimeFrameTruncatesToMicroseconds(t *testing.T) {
	start := time.Date(2030, 1, 1, 9, 0, 0, 123456789, time.UTC)

	frame, err := domain.NewTimeFrame(start, start.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if want := time.Date(2030, 1, 1, 9, 0, 0, 123456000, time.UTC); !frame.Start().Equal(want) {
		t.Errorf("start = %v, want %v", frame.Start(), want)
	}
	if want := time.Date(2030, 1, 1, 10, 0, 0, 123456000, time.UTC); !frame.End().Equal(want) {
		t.Errorf("end = %v, want %v", frame.End(), want)
	}
}

func TestNewTimeFrameNormalizesToUTC(t *testing.T) {
	zone := time.FixedZone("plus-two", 2*3600)

	frame, err := domain.NewTimeFrame(at(0).In(zone), at(1).In(zone))
	if err != nil {
		t.Fatal(err)
	}
	if frame.Start().Location() != time.UTC || frame.End().Location() != time.UTC {
		t.Error("the frame must be in UTC")
	}
}

// randomLayout builds slots that do not overlap, at random positions, each randomly busy or free.
func randomLayout(rng *rand.Rand) []domain.Occupancy {
	gaps := []float64{0, 0, 0, 0.25, 0.5, 1}
	lengths := []float64{0.25, 0.5, 1, 2}
	var layout []domain.Occupancy
	for cursor := 0.0; cursor < 14; {
		cursor += gaps[rng.Intn(len(gaps))]
		length := lengths[rng.Intn(len(lengths))]
		layout = append(layout, occupancy(cursor, length, rng.Float64() < 0.3))
		cursor += length
	}
	return layout
}

// The result must cover the frame exactly, with no gap and no overlap, and neighbors of one kind
// must be merged (success criterion SC-002 of specification 003).
func TestIntervalsCoverTheFrameExactlyAndAlternateKinds(t *testing.T) {
	starts := []float64{-3, -1, 0, 2}
	lengths := []float64{1, 4, 8}
	for seed := int64(0); seed < 200; seed++ {
		rng := rand.New(rand.NewSource(seed))
		from := starts[rng.Intn(len(starts))]
		frame := frameOf(t, from, from+lengths[rng.Intn(len(lengths))])

		intervals := domain.Calculate(frame, randomLayout(rng))

		if len(intervals) == 0 {
			t.Fatalf("seed %d: no intervals", seed)
		}
		if !intervals[0].Start.Equal(frame.Start()) || !intervals[len(intervals)-1].End.Equal(frame.End()) {
			t.Fatalf("seed %d: the result does not span the frame: %v", seed, intervals)
		}
		for i, interval := range intervals {
			if !interval.End.After(interval.Start) {
				t.Fatalf("seed %d: empty interval %v", seed, interval)
			}
			if i == 0 {
				continue
			}
			if !intervals[i-1].End.Equal(interval.Start) {
				t.Fatalf("seed %d: gap or overlap between %v and %v", seed, intervals[i-1], interval)
			}
			if intervals[i-1].Kind == interval.Kind {
				t.Fatalf("seed %d: neighbors of one kind must be merged: %v and %v", seed, intervals[i-1], interval)
			}
		}
	}
}
