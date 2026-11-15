// Package observability publishes the Prometheus metrics of the service. The metric names, types,
// and labels equal the metrics of the Java service, so one dashboard can show both services.
package observability

import (
	"net/http"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/prometheus/client_golang/prometheus/promhttp"

	"github.com/sharifitabar/mini-doodle/go/internal/application"
)

// applicationName is the value of the application label that every metric carries.
const applicationName = "mini-doodle"

// httpLabels are the labels of the http_server_requests_seconds family, in the order of the
// label values that observeHTTP passes.
var httpLabels = []string{"error", "exception", "method", "outcome", "status", "uri"}

// timerSpec describes one timer of the Java service: a summary and a *_max gauge.
type timerSpec struct {
	name string
	help string
}

var timerSpecs = map[application.Operation]timerSpec{
	application.OpSlotCreate:        {"minidoodle_slots_create_seconds", "Latency of slot creation"},
	application.OpSlotList:          {"minidoodle_slots_list_seconds", "Latency of slot listing"},
	application.OpMeetingBook:       {"minidoodle_meetings_book_seconds", "Latency of booking a meeting"},
	application.OpMeetingGet:        {"minidoodle_meetings_get_seconds", "Latency of retrieving a meeting"},
	application.OpMeetingCancel:     {"minidoodle_meetings_cancel_seconds", "Latency of cancelling a meeting"},
	application.OpAvailabilityQuery: {"minidoodle_availability_query_seconds", "Latency of an availability query"},
}

type timer struct {
	summary prometheus.Summary
	max     *windowMax
}

// Metrics holds the metrics of the service. It implements application.Metrics, and it serves the
// scrape endpoint and the HTTP middleware.
type Metrics struct {
	registry *prometheus.Registry
	now      func() time.Time

	httpDuration *prometheus.HistogramVec
	httpMax      *maxVec

	slotsCreated        prometheus.Counter
	slotsUpdated        prometheus.Counter
	slotsDeleted        prometheus.Counter
	meetingsBooked      prometheus.Counter
	meetingsViewed      prometheus.Counter
	meetingsCancelled   prometheus.Counter
	availabilityQueries prometheus.Counter

	outboxPublished prometheus.Counter
	outboxFailed    prometheus.Counter
	outboxPending   prometheus.Gauge

	timers map[application.Operation]*timer
}

var (
	_ application.Metrics       = (*Metrics)(nil)
	_ application.OutboxMetrics = (*Metrics)(nil)
)

// New returns the metrics with a registry of its own.
func New() *Metrics { return newMetrics(time.Now) }

func newMetrics(now func() time.Time) *Metrics {
	registry := prometheus.NewRegistry()
	// Micrometer adds the application tag to every meter. The wrapper does the same.
	reg := prometheus.WrapRegistererWith(prometheus.Labels{"application": applicationName}, registry)

	counter := func(name, help string) prometheus.Counter {
		c := prometheus.NewCounter(prometheus.CounterOpts{Name: name, Help: help})
		reg.MustRegister(c)
		return c
	}

	m := &Metrics{
		registry: registry,
		now:      now,
		httpDuration: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name:    "http_server_requests_seconds",
			Buckets: httpBuckets,
		}, httpLabels),
		httpMax: newMaxVec("http_server_requests_seconds_max", "", httpLabels, now),

		// The slot-created counter has the name that Micrometer gives it: the client library of the
		// Java service removes the reserved "_created" suffix.
		slotsCreated:        counter("minidoodle_slots_total", "Number of slots created"),
		slotsUpdated:        counter("minidoodle_slots_updated_total", "Number of slots updated (status or time)"),
		slotsDeleted:        counter("minidoodle_slots_deleted_total", "Number of slots deleted"),
		meetingsBooked:      counter("minidoodle_meetings_booked_total", "Number of meetings booked"),
		meetingsViewed:      counter("minidoodle_meetings_viewed_total", "Number of meeting retrievals"),
		meetingsCancelled:   counter("minidoodle_meetings_cancelled_total", "Number of meetings cancelled"),
		availabilityQueries: counter("minidoodle_availability_queries_total", "Number of availability queries"),

		outboxPublished: counter("minidoodle_outbox_published_total", "Number of events delivered to the delivery target"),
		outboxFailed:    counter("minidoodle_outbox_failed_total", "Number of failed delivery attempts"),
		outboxPending: prometheus.NewGauge(prometheus.GaugeOpts{
			Name: "minidoodle_outbox_pending",
			Help: "Number of events that wait for delivery",
		}),

		timers: make(map[application.Operation]*timer, len(timerSpecs)),
	}
	reg.MustRegister(m.httpDuration, m.httpMax, m.outboxPending)

	for op, spec := range timerSpecs {
		t := &timer{
			summary: prometheus.NewSummary(prometheus.SummaryOpts{Name: spec.name, Help: spec.help}),
			max:     newWindowMax(now, maxWindowExpiry),
		}
		reg.MustRegister(t.summary, prometheus.NewGaugeFunc(
			prometheus.GaugeOpts{Name: spec.name + "_max", Help: spec.help}, t.max.Value))
		m.timers[op] = t
	}

	// The runtime and process metrics take the place of the JVM metrics of the Java service.
	reg.MustRegister(collectors.NewGoCollector(), collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}))
	return m
}

// Handler serves the metrics in the Prometheus text format.
func (m *Metrics) Handler() http.Handler {
	return promhttp.HandlerFor(m.registry, promhttp.HandlerOpts{})
}

// SlotCreated counts a created slot.
func (m *Metrics) SlotCreated() { m.slotsCreated.Inc() }

// SlotUpdated counts an updated slot.
func (m *Metrics) SlotUpdated() { m.slotsUpdated.Inc() }

// SlotDeleted counts a deleted slot.
func (m *Metrics) SlotDeleted() { m.slotsDeleted.Inc() }

// MeetingBooked counts a booked meeting.
func (m *Metrics) MeetingBooked() { m.meetingsBooked.Inc() }

// MeetingViewed counts a read of a meeting.
func (m *Metrics) MeetingViewed() { m.meetingsViewed.Inc() }

// MeetingCancelled counts a cancelled meeting.
func (m *Metrics) MeetingCancelled() { m.meetingsCancelled.Inc() }

// AvailabilityQueried counts an availability query.
func (m *Metrics) AvailabilityQueried() { m.availabilityQueries.Inc() }

// Published counts one event that the delivery target received.
func (m *Metrics) Published() { m.outboxPublished.Inc() }

// Failed counts one failed delivery attempt.
func (m *Metrics) Failed() { m.outboxFailed.Inc() }

// Pending sets the number of events that wait for delivery, including blocked events.
func (m *Metrics) Pending(count int) { m.outboxPending.Set(float64(count)) }

// Observe records the duration of one call of the operation.
func (m *Metrics) Observe(op application.Operation, elapsed time.Duration) {
	t, ok := m.timers[op]
	if !ok {
		return
	}
	seconds := elapsed.Seconds()
	t.summary.Observe(seconds)
	t.max.Observe(seconds)
}

// observeHTTP records one HTTP request. A request without an exception has "none" as the
// exception and as the error, as in the Java service.
func (m *Metrics) observeHTTP(method, uri string, status int, exception string, elapsed time.Duration) {
	values := []string{exception, exception, method, outcomeOf(status), statusText(status), uri}
	seconds := elapsed.Seconds()
	m.httpDuration.WithLabelValues(values...).Observe(seconds)
	m.httpMax.observe(values, seconds)
}
