package observability

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	dto "github.com/prometheus/client_model/go"

	"github.com/sharifitabar/mini-doodle/go/internal/application"
)

// family returns the metric family with the name, or fails the test.
func family(t *testing.T, m *Metrics, name string) *dto.MetricFamily {
	t.Helper()
	families, err := m.registry.Gather()
	if err != nil {
		t.Fatalf("gather: %v", err)
	}
	for _, f := range families {
		if f.GetName() == name {
			return f
		}
	}
	t.Fatalf("metric family %s does not exist", name)
	return nil
}

func labelsOf(metric *dto.Metric) map[string]string {
	labels := map[string]string{}
	for _, pair := range metric.GetLabel() {
		labels[pair.GetName()] = pair.GetValue()
	}
	return labels
}

// find returns the metric of the family whose labels include all wanted labels.
func find(t *testing.T, f *dto.MetricFamily, want map[string]string) *dto.Metric {
	t.Helper()
	for _, metric := range f.GetMetric() {
		got := labelsOf(metric)
		match := true
		for k, v := range want {
			if got[k] != v {
				match = false
			}
		}
		if match {
			return metric
		}
	}
	t.Fatalf("%s has no series with labels %v; series: %v", f.GetName(), want, f.GetMetric())
	return nil
}

func recoverWith500(w http.ResponseWriter, _ *http.Request, _ any) {
	http.Error(w, "recovered", http.StatusInternalServerError)
}

func testRoutes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/slots/{slotId}", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	mux.HandleFunc("POST /api/v1/slots", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusCreated)
	})
	mux.HandleFunc("GET /fail", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	})
	mux.HandleFunc("GET /implicit", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("ok"))
	})
	mux.HandleFunc("GET /panic", func(http.ResponseWriter, *http.Request) { panic("boom") })
	mux.HandleFunc("GET /late-panic", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusAccepted)
		panic("boom after the header")
	})
	return mux
}

func serve(m *Metrics, method, path string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	m.Middleware(testRoutes(), recoverWith500).ServeHTTP(rec, httptest.NewRequest(method, path, nil))
	return rec
}

func TestMiddlewareRecordsTheLabelsOfJava(t *testing.T) {
	m := New()
	serve(m, http.MethodGet, "/api/v1/slots/6f1c")
	serve(m, http.MethodGet, "/api/v1/slots/9a2d") // another id, the same route
	serve(m, http.MethodPost, "/api/v1/slots")

	f := family(t, m, "http_server_requests_seconds")
	if f.GetType() != dto.MetricType_HISTOGRAM {
		t.Fatalf("type = %v, want histogram", f.GetType())
	}
	get := find(t, f, map[string]string{
		"application": "mini-doodle", "error": "none", "exception": "none", "method": "GET",
		"outcome": "SUCCESS", "status": "200", "uri": "/api/v1/slots/{slotId}",
	})
	if got := get.GetHistogram().GetSampleCount(); got != 2 {
		t.Errorf("GET sample count = %d, want 2: the route template must hide the slot id", got)
	}
	find(t, f, map[string]string{"method": "POST", "status": "201", "uri": "/api/v1/slots", "outcome": "SUCCESS"})
	if n := len(f.GetMetric()); n != 2 {
		t.Errorf("%d series, want 2", n)
	}
	for _, metric := range f.GetMetric() {
		if got := len(metric.GetLabel()); got != 7 {
			t.Errorf("a series has %d labels, want 7 (the labels of the Java service): %v", got, labelsOf(metric))
		}
	}
}

func TestMiddlewareClassifiesTheOutcome(t *testing.T) {
	m := New()
	serve(m, http.MethodGet, "/fail")
	serve(m, http.MethodGet, "/implicit") // no WriteHeader call: the status is 200

	f := family(t, m, "http_server_requests_seconds")
	find(t, f, map[string]string{"uri": "/fail", "status": "500", "outcome": "SERVER_ERROR", "exception": "none"})
	find(t, f, map[string]string{"uri": "/implicit", "status": "200", "outcome": "SUCCESS"})
}

func TestOutcomeOf(t *testing.T) {
	for status, want := range map[int]string{
		100: "INFORMATIONAL", 200: "SUCCESS", 204: "SUCCESS", 301: "REDIRECTION",
		400: "CLIENT_ERROR", 404: "CLIENT_ERROR", 503: "SERVER_ERROR",
	} {
		if got := outcomeOf(status); got != want {
			t.Errorf("outcomeOf(%d) = %s, want %s", status, got, want)
		}
	}
}

// Spring answers an unknown path with "/**" and a wrong method with "UNKNOWN".
func TestMiddlewareLabelsUnmatchedRequestsLikeJava(t *testing.T) {
	m := New()
	serve(m, http.MethodGet, "/no/such/path")
	serve(m, http.MethodPut, "/api/v1/slots")

	f := family(t, m, "http_server_requests_seconds")
	find(t, f, map[string]string{"uri": "/**", "status": "404", "method": "GET", "outcome": "CLIENT_ERROR"})
	find(t, f, map[string]string{"uri": "UNKNOWN", "status": "405", "method": "PUT", "outcome": "CLIENT_ERROR"})
}

func TestMiddlewareStopsAPanicAndRecordsIt(t *testing.T) {
	m := New()

	rec := serve(m, http.MethodGet, "/panic")

	if rec.Code != http.StatusInternalServerError || !strings.Contains(rec.Body.String(), "recovered") {
		t.Errorf("status = %d, body %q: the recoverer must answer", rec.Code, rec.Body)
	}
	find(t, family(t, m, "http_server_requests_seconds"), map[string]string{
		"uri": "/panic", "status": "500", "outcome": "SERVER_ERROR", "exception": "panic", "error": "panic",
	})
}

func TestMiddlewareDoesNotAnswerTwice(t *testing.T) {
	m := New()

	rec := serve(m, http.MethodGet, "/late-panic")

	if rec.Code != http.StatusAccepted || strings.Contains(rec.Body.String(), "recovered") {
		t.Errorf("status = %d, body %q: a started answer must stay as it is", rec.Code, rec.Body)
	}
	find(t, family(t, m, "http_server_requests_seconds"), map[string]string{"uri": "/late-panic", "exception": "panic"})
}

func TestHistogramUsesTheBucketsOfJava(t *testing.T) {
	m := New()
	serve(m, http.MethodGet, "/fail")

	f := family(t, m, "http_server_requests_seconds")
	buckets := f.GetMetric()[0].GetHistogram().GetBucket()
	if len(buckets) != 68 || len(httpBuckets) != 68 {
		t.Fatalf("%d buckets (list of %d), want 68", len(buckets), len(httpBuckets))
	}
	for i, b := range buckets {
		if b.GetUpperBound() != httpBuckets[i] {
			t.Errorf("bucket %d = %v, want %v", i, b.GetUpperBound(), httpBuckets[i])
		}
	}
	if buckets[0].GetUpperBound() != 0.001 || buckets[67].GetUpperBound() != 30 {
		t.Errorf("the bounds must run from 1 ms to 30 s, got %v .. %v", buckets[0].GetUpperBound(), buckets[67].GetUpperBound())
	}
}

func TestHTTPMaxGaugeFollowsTheSlowestRequest(t *testing.T) {
	m := New()
	m.observeHTTP("GET", "/x", 200, "none", 20*time.Millisecond)
	m.observeHTTP("GET", "/x", 200, "none", 80*time.Millisecond)
	m.observeHTTP("GET", "/x", 200, "none", 10*time.Millisecond)

	f := family(t, m, "http_server_requests_seconds_max")
	if f.GetType() != dto.MetricType_GAUGE {
		t.Fatalf("type = %v, want gauge", f.GetType())
	}
	if got := find(t, f, map[string]string{"uri": "/x"}).GetGauge().GetValue(); got < 0.0799 || got > 0.0801 {
		t.Errorf("max = %v, want 0.08", got)
	}
}

func TestCountersCountEachEvent(t *testing.T) {
	m := New()
	m.SlotCreated()
	m.SlotCreated()
	m.SlotUpdated()
	m.SlotDeleted()
	m.MeetingBooked()
	m.MeetingViewed()
	m.MeetingCancelled()
	m.AvailabilityQueried()

	for name, want := range map[string]float64{
		"minidoodle_slots_total":                2, // the name of the slot-created counter in the Java service
		"minidoodle_slots_updated_total":        1,
		"minidoodle_slots_deleted_total":        1,
		"minidoodle_meetings_booked_total":      1,
		"minidoodle_meetings_viewed_total":      1,
		"minidoodle_meetings_cancelled_total":   1,
		"minidoodle_availability_queries_total": 1,
	} {
		f := family(t, m, name)
		if f.GetType() != dto.MetricType_COUNTER {
			t.Errorf("%s: type = %v, want counter", name, f.GetType())
		}
		if got := f.GetMetric()[0].GetCounter().GetValue(); got != want {
			t.Errorf("%s = %v, want %v", name, got, want)
		}
	}
}

func TestTimersKeepCountSumAndMax(t *testing.T) {
	m := New()
	m.Observe(application.OpSlotCreate, 250*time.Millisecond)
	m.Observe(application.OpSlotCreate, 100*time.Millisecond)
	m.Observe(application.Operation(99), time.Second) // an unknown operation changes nothing

	summary := family(t, m, "minidoodle_slots_create_seconds")
	if summary.GetType() != dto.MetricType_SUMMARY {
		t.Fatalf("type = %v, want summary", summary.GetType())
	}
	s := summary.GetMetric()[0].GetSummary()
	if s.GetSampleCount() != 2 || s.GetSampleSum() < 0.3499 || s.GetSampleSum() > 0.3501 {
		t.Errorf("count = %d, sum = %v, want 2 and 0.35", s.GetSampleCount(), s.GetSampleSum())
	}
	if len(s.GetQuantile()) != 0 {
		t.Errorf("a timer must not publish quantiles, like the Java timers: %v", s.GetQuantile())
	}
	max := family(t, m, "minidoodle_slots_create_seconds_max")
	if max.GetType() != dto.MetricType_GAUGE || max.GetMetric()[0].GetGauge().GetValue() != 0.25 {
		t.Errorf("max = %v, want a gauge of 0.25", max)
	}
}

func TestEveryTimerHasASummaryAndAMaxGauge(t *testing.T) {
	m := New()
	for op := range timerSpecs {
		m.Observe(op, time.Millisecond)
	}
	if len(timerSpecs) != 6 {
		t.Errorf("%d timers, want the 6 timers of the Java service", len(timerSpecs))
	}
	for _, spec := range timerSpecs {
		family(t, m, spec.name)
		family(t, m, spec.name+"_max")
	}
}

func TestEveryMetricCarriesTheApplicationLabel(t *testing.T) {
	m := New()
	serve(m, http.MethodGet, "/fail")
	m.SlotCreated()
	m.Observe(application.OpSlotList, time.Millisecond)

	families, err := m.registry.Gather()
	if err != nil {
		t.Fatal(err)
	}
	if len(families) < 20 {
		t.Fatalf("only %d families", len(families))
	}
	for _, f := range families {
		for _, metric := range f.GetMetric() {
			if got := labelsOf(metric)["application"]; got != "mini-doodle" {
				t.Errorf("%s: application label = %q, want mini-doodle", f.GetName(), got)
			}
		}
	}
}

func TestHandlerServesThePrometheusTextFormat(t *testing.T) {
	m := New()
	m.SlotCreated()
	rec := httptest.NewRecorder()

	m.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/actuator/prometheus", nil))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/plain; version=0.0.4") {
		t.Errorf("Content-Type = %q", ct)
	}
	body := rec.Body.String()
	for _, want := range []string{
		"# HELP minidoodle_slots_total Number of slots created",
		"# TYPE minidoodle_slots_total counter",
		`minidoodle_slots_total{application="mini-doodle"} 1`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("the output lacks %q", want)
		}
	}
}

func TestRuntimeMetricsExist(t *testing.T) {
	m := New()

	family(t, m, "go_goroutines")
	family(t, m, "process_cpu_seconds_total")
}
