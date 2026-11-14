package observability

import (
	"sync"
	"time"

	"github.com/prometheus/client_golang/prometheus"
)

// Micrometer reports the maximum of a timer over a sliding window: 2 minutes, in 3 buffers.
// The Java service publishes this value as the *_max gauges. windowMax does the same.
const (
	maxWindowExpiry = 2 * time.Minute
	maxWindowBuffer = 3
)

// windowMax is a maximum that forgets values after about the window expiry.
// Every observation updates all buffers. The oldest buffer is cleared when the window moves on.
type windowMax struct {
	mu         sync.Mutex
	now        func() time.Time
	period     time.Duration
	buffers    [maxWindowBuffer]float64
	head       int
	lastRotate time.Time
}

func newWindowMax(now func() time.Time, expiry time.Duration) *windowMax {
	return &windowMax{now: now, period: expiry / maxWindowBuffer, lastRotate: now()}
}

// Observe records a value.
func (w *windowMax) Observe(value float64) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.rotate()
	for i := range w.buffers {
		if value > w.buffers[i] {
			w.buffers[i] = value
		}
	}
}

// Value returns the maximum of the current window. It is 0 when the window holds no value.
func (w *windowMax) Value() float64 {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.rotate()
	return w.buffers[w.head]
}

// rotate moves the window forward by whole periods. The caller holds the lock.
func (w *windowMax) rotate() {
	elapsed := w.now().Sub(w.lastRotate)
	if elapsed < w.period {
		return
	}
	steps := int(elapsed / w.period)
	if steps >= maxWindowBuffer {
		w.buffers = [maxWindowBuffer]float64{}
		w.head = 0
	} else {
		for i := 0; i < steps; i++ {
			w.buffers[w.head] = 0
			w.head = (w.head + 1) % maxWindowBuffer
		}
	}
	w.lastRotate = w.lastRotate.Add(time.Duration(steps) * w.period)
}

// maxVec is a gauge family with one windowMax for each label set.
type maxVec struct {
	desc   *prometheus.Desc
	now    func() time.Time
	mu     sync.Mutex
	series map[string]*maxSeries
}

type maxSeries struct {
	values []string
	max    *windowMax
}

func newMaxVec(name, help string, labels []string, now func() time.Time) *maxVec {
	return &maxVec{
		desc:   prometheus.NewDesc(name, help, labels, nil),
		now:    now,
		series: make(map[string]*maxSeries),
	}
}

// observe records a value for one label set. The values follow the order of the labels.
func (v *maxVec) observe(labelValues []string, value float64) {
	key := ""
	for _, s := range labelValues {
		key += s + "\xff"
	}
	v.mu.Lock()
	series, ok := v.series[key]
	if !ok {
		series = &maxSeries{values: append([]string(nil), labelValues...), max: newWindowMax(v.now, maxWindowExpiry)}
		v.series[key] = series
	}
	v.mu.Unlock()
	series.max.Observe(value)
}

// Describe sends the description of the gauge family.
func (v *maxVec) Describe(ch chan<- *prometheus.Desc) { ch <- v.desc }

// Collect sends the current maximum of each label set.
func (v *maxVec) Collect(ch chan<- prometheus.Metric) {
	v.mu.Lock()
	all := make([]*maxSeries, 0, len(v.series))
	for _, s := range v.series {
		all = append(all, s)
	}
	v.mu.Unlock()
	for _, s := range all {
		ch <- prometheus.MustNewConstMetric(v.desc, prometheus.GaugeValue, s.max.Value(), s.values...)
	}
}
