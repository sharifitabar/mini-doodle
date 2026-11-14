package observability

import (
	"sync"
	"testing"
	"time"
)

// fakeClock is a clock that a test moves by hand.
type fakeClock struct {
	mu  sync.Mutex
	now time.Time
}

func newFakeClock() *fakeClock { return &fakeClock{now: time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)} }

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

func TestWindowMaxIsZeroWithoutObservations(t *testing.T) {
	w := newWindowMax(newFakeClock().Now, maxWindowExpiry)

	if got := w.Value(); got != 0 {
		t.Errorf("Value = %v, want 0", got)
	}
}

func TestWindowMaxKeepsTheLargestValue(t *testing.T) {
	w := newWindowMax(newFakeClock().Now, maxWindowExpiry)

	w.Observe(5)
	w.Observe(3)
	w.Observe(7)
	w.Observe(1)

	if got := w.Value(); got != 7 {
		t.Errorf("Value = %v, want 7", got)
	}
}

// The value must stay for the whole window and then disappear, as in Micrometer: 2 minutes in
// 3 buffers of 40 seconds.
func TestWindowMaxForgetsAValueAfterTheWindow(t *testing.T) {
	clock := newFakeClock()
	w := newWindowMax(clock.Now, maxWindowExpiry)
	w.Observe(5)

	for _, step := range []struct {
		advance time.Duration
		want    float64
	}{
		{39 * time.Second, 5}, // t = 39 s
		{40 * time.Second, 5}, // t = 79 s
		{40 * time.Second, 5}, // t = 119 s
		{2 * time.Second, 0},  // t = 121 s: the window has passed
		{time.Second, 0},      // still empty
	} {
		clock.Advance(step.advance)
		if got := w.Value(); got != step.want {
			t.Errorf("after %v: Value = %v, want %v", clock.Now().Sub(time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)), got, step.want)
		}
	}
}

func TestWindowMaxLaterValuesExtendTheWindow(t *testing.T) {
	clock := newFakeClock()
	w := newWindowMax(clock.Now, maxWindowExpiry)
	w.Observe(5)
	clock.Advance(100 * time.Second)
	w.Observe(2) // smaller than 5, which is still in the window

	if got := w.Value(); got != 5 {
		t.Errorf("Value = %v, want 5 while the larger value is in the window", got)
	}

	clock.Advance(30 * time.Second) // t = 130 s: 5 has passed, 2 has not
	if got := w.Value(); got != 2 {
		t.Errorf("Value = %v, want 2", got)
	}
}

func TestWindowMaxResetsAfterALongPause(t *testing.T) {
	clock := newFakeClock()
	w := newWindowMax(clock.Now, maxWindowExpiry)
	w.Observe(9)

	clock.Advance(time.Hour)

	if got := w.Value(); got != 0 {
		t.Errorf("Value = %v, want 0", got)
	}
	w.Observe(1)
	if got := w.Value(); got != 1 {
		t.Errorf("Value after a new observation = %v, want 1", got)
	}
}

func TestWindowMaxIsSafeForConcurrentUse(t *testing.T) {
	w := newWindowMax(time.Now, maxWindowExpiry)
	var wg sync.WaitGroup
	for i := 1; i <= 50; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			w.Observe(float64(i))
			_ = w.Value()
		}()
	}
	wg.Wait()

	if got := w.Value(); got != 50 {
		t.Errorf("Value = %v, want 50", got)
	}
}
