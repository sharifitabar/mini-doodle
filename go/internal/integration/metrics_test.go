package integration_test

import (
	"bufio"
	"bytes"
	"net/http"
	"os"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/google/uuid"
	dto "github.com/prometheus/client_model/go"
	"github.com/prometheus/common/expfmt"
	"github.com/prometheus/common/model"
)

// javaFamiliesFile lists the metric families of the Java service, from a live scrape.
const javaFamiliesFile = "../../testdata/java-metric-families.txt"

type familyInfo struct {
	typ    string
	labels []string
}

// inScope reports whether Go must publish the family. The JVM, Tomcat, HikariCP, and logging
// families of the Java service cannot exist in a Go service.
func inScope(name string) bool {
	return strings.HasPrefix(name, "minidoodle_") || strings.HasPrefix(name, "http_server_requests_seconds")
}

// deferredToOutbox lists the families of the outbox. The outbox is milestone 6 of specification 010.
func deferredToOutbox(name string) bool { return strings.HasPrefix(name, "minidoodle_outbox_") }

func readJavaFamilies(t *testing.T) map[string]familyInfo {
	t.Helper()
	file, err := os.Open(javaFamiliesFile)
	if err != nil {
		t.Fatalf("open %s: %v", javaFamiliesFile, err)
	}
	defer func() { _ = file.Close() }()

	families := map[string]familyInfo{}
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) != 3 {
			t.Fatalf("bad line in %s: %q", javaFamiliesFile, line)
		}
		info := familyInfo{typ: fields[1]}
		if fields[2] != "-" {
			info.labels = strings.Split(fields[2], ",")
		}
		families[fields[0]] = info
	}
	if err := scanner.Err(); err != nil {
		t.Fatal(err)
	}
	return families
}

// scrape reads /actuator/prometheus and parses the answer.
func scrape(t *testing.T) (map[string]*dto.MetricFamily, reply) {
	t.Helper()
	r := call(t, http.MethodGet, "/actuator/prometheus", nil, nil)
	if r.status != http.StatusOK {
		t.Fatalf("scrape: status %d: %s", r.status, r.body)
	}
	parser := expfmt.NewTextParser(model.UTF8Validation)
	families, err := parser.TextToMetricFamilies(bytes.NewReader(r.body))
	if err != nil {
		t.Fatalf("the scrape is not valid Prometheus text: %v", err)
	}
	return families, r
}

func labelNames(f *dto.MetricFamily) []string {
	set := map[string]bool{}
	for _, metric := range f.GetMetric() {
		for _, pair := range metric.GetLabel() {
			if pair.GetName() != "le" && pair.GetName() != "quantile" {
				set[pair.GetName()] = true
			}
		}
	}
	names := make([]string, 0, len(set))
	for name := range set {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// total adds the counter values or the summary counts of a family. A missing family counts 0.
func total(families map[string]*dto.MetricFamily, name string) float64 {
	f, ok := families[name]
	if !ok {
		return 0
	}
	var sum float64
	for _, metric := range f.GetMetric() {
		switch f.GetType() {
		case dto.MetricType_COUNTER:
			sum += metric.GetCounter().GetValue()
		case dto.MetricType_SUMMARY:
			sum += float64(metric.GetSummary().GetSampleCount())
		case dto.MetricType_HISTOGRAM:
			sum += float64(metric.GetHistogram().GetSampleCount())
		case dto.MetricType_GAUGE:
			sum += metric.GetGauge().GetValue()
		}
	}
	return sum
}

// requestCount returns the number of recorded requests with the labels.
func requestCount(families map[string]*dto.MetricFamily, want map[string]string) float64 {
	f, ok := families["http_server_requests_seconds"]
	if !ok {
		return 0
	}
	var sum float64
	for _, metric := range f.GetMetric() {
		got := map[string]string{}
		for _, pair := range metric.GetLabel() {
			got[pair.GetName()] = pair.GetValue()
		}
		match := true
		for k, v := range want {
			if got[k] != v {
				match = false
			}
		}
		if match {
			sum += float64(metric.GetHistogram().GetSampleCount())
		}
	}
	return sum
}

// useEveryEndpoint calls each endpoint once, with successes and failures.
func useEveryEndpoint(t *testing.T) {
	t.Helper()
	user := newUser(t)
	ghost := uuid.New()

	slot := createSlot(t, user, 0, 60)
	id := slot["id"].(string)
	call(t, http.MethodGet, "/api/v1/slots?limit=5", &user, nil)
	call(t, http.MethodGet, "/api/v1/slots/"+id, &user, nil)
	call(t, http.MethodPatch, "/api/v1/slots/"+id, &user, map[string]any{"durationMinutes": 45})
	call(t, http.MethodPost, meetingPath(slot), &user, validMeeting)
	call(t, http.MethodGet, meetingPath(slot), &user, nil)
	availability(t, &user, at(0), at(600))
	call(t, http.MethodDelete, meetingPath(slot), &user, nil)
	call(t, http.MethodDelete, "/api/v1/slots/"+id, &user, nil)

	// Failures: not found (404), validation (400), unknown caller (403), unknown path (404), wrong method (405).
	call(t, http.MethodGet, "/api/v1/slots/"+uuid.NewString(), &user, nil)
	call(t, http.MethodPost, "/api/v1/slots", &user, `{"durationMinutes":0}`)
	call(t, http.MethodGet, "/api/v1/slots", &ghost, nil)
	call(t, http.MethodGet, "/api/v1/no/such/path", &user, nil)
	call(t, http.MethodPut, "/api/v1/slots", &user, nil)
	call(t, http.MethodGet, "/actuator/health", nil, nil)
}

func TestMetricFamiliesMatchTheJavaService(t *testing.T) {
	requireDocker(t)
	java := readJavaFamilies(t)
	useEveryEndpoint(t)

	families, _ := scrape(t)

	checked := 0
	for name, want := range java {
		if !inScope(name) || deferredToOutbox(name) {
			continue
		}
		checked++
		got, ok := families[name]
		if !ok {
			t.Errorf("the Go service does not publish %s (%s, labels %v)", name, want.typ, want.labels)
			continue
		}
		if gotType := strings.ToLower(got.GetType().String()); gotType != want.typ {
			t.Errorf("%s: type %s, want %s", name, gotType, want.typ)
		}
		gotLabels, wantLabels := labelNames(got), append([]string(nil), want.labels...)
		sort.Strings(wantLabels)
		if strings.Join(gotLabels, ",") != strings.Join(wantLabels, ",") {
			t.Errorf("%s: labels %v, want %v", name, gotLabels, wantLabels)
		}
	}
	if checked < 20 {
		t.Fatalf("only %d families checked: the list %s looks wrong", checked, javaFamiliesFile)
	}

	// Go must not publish a family in these namespaces that the Java service lacks.
	for name := range families {
		if _, known := java[name]; !known && inScope(name) && !deferredToOutbox(name) {
			t.Errorf("the Go service publishes %s, which the Java service does not", name)
		}
	}
}

func TestEveryMetricCarriesTheApplicationLabel(t *testing.T) {
	requireDocker(t)

	families, _ := scrape(t)

	for name, f := range families {
		for _, metric := range f.GetMetric() {
			found := false
			for _, pair := range metric.GetLabel() {
				if pair.GetName() == "application" && pair.GetValue() == "mini-doodle" {
					found = true
				}
			}
			if !found {
				t.Errorf("%s has a series without application=mini-doodle", name)
			}
		}
	}
}

func TestScrapeAnswersInThePrometheusTextFormat(t *testing.T) {
	requireDocker(t)

	_, r := scrape(t)

	if ct := r.header.Get("Content-Type"); !strings.HasPrefix(ct, "text/plain; version=0.0.4") {
		t.Errorf("Content-Type = %q", ct)
	}
}

func TestCountersAndTimersFollowTheUseCases(t *testing.T) {
	requireDocker(t)
	user := newUser(t)
	before, _ := scrape(t)

	slot := createSlot(t, user, 0, 60)
	id := slot["id"].(string)
	call(t, http.MethodGet, "/api/v1/slots", &user, nil)
	call(t, http.MethodPatch, "/api/v1/slots/"+id, &user, map[string]any{"durationMinutes": 45})
	call(t, http.MethodPost, meetingPath(slot), &user, validMeeting)
	call(t, http.MethodGet, meetingPath(slot), &user, nil)
	availability(t, &user, at(0), at(600))
	call(t, http.MethodDelete, meetingPath(slot), &user, nil)
	call(t, http.MethodDelete, "/api/v1/slots/"+id, &user, nil)
	after, _ := scrape(t)

	for name, want := range map[string]float64{
		"minidoodle_slots_total":                1,
		"minidoodle_slots_updated_total":        1,
		"minidoodle_slots_deleted_total":        1,
		"minidoodle_meetings_booked_total":      1,
		"minidoodle_meetings_viewed_total":      1,
		"minidoodle_meetings_cancelled_total":   1,
		"minidoodle_availability_queries_total": 1,
		"minidoodle_slots_create_seconds":       1,
		"minidoodle_slots_list_seconds":         1,
		"minidoodle_meetings_book_seconds":      1,
		"minidoodle_meetings_get_seconds":       1,
		"minidoodle_meetings_cancel_seconds":    1,
		"minidoodle_availability_query_seconds": 1,
	} {
		if got := total(after, name) - total(before, name); got != want {
			t.Errorf("%s changed by %v, want %v", name, got, want)
		}
	}
}

// A counter counts a success. A timer records every call, as the Java timers do.
func TestRejectedOperationsAreTimedButNotCounted(t *testing.T) {
	requireDocker(t)
	user := newUser(t)
	slot := createSlot(t, user, 0, 60)
	call(t, http.MethodPost, meetingPath(slot), &user, validMeeting)
	before, _ := scrape(t)

	call(t, http.MethodPost, "/api/v1/slots", &user, map[string]any{"startAt": at(0), "durationMinutes": 30}) // overlap: 409
	call(t, http.MethodPost, meetingPath(slot), &user, validMeeting)                                          // already booked: 409
	call(t, http.MethodDelete, "/api/v1/slots/"+slot["id"].(string), &user, nil)                              // has a meeting: 409
	other := createSlot(t, user, 600, 30)
	call(t, http.MethodGet, meetingPath(other), &user, nil) // no meeting: 404
	after, _ := scrape(t)

	delta := func(name string) float64 { return total(after, name) - total(before, name) }
	// createSlot for "other" succeeded once. The overlapping request failed.
	if got := delta("minidoodle_slots_total"); got != 1 {
		t.Errorf("slots created changed by %v, want 1 (only the successful create)", got)
	}
	if got := delta("minidoodle_slots_create_seconds"); got != 2 {
		t.Errorf("create timer changed by %v, want 2 (success and failure)", got)
	}
	if got := delta("minidoodle_meetings_booked_total"); got != 0 {
		t.Errorf("meetings booked changed by %v, want 0", got)
	}
	if got := delta("minidoodle_meetings_book_seconds"); got != 1 {
		t.Errorf("book timer changed by %v, want 1", got)
	}
	if got := delta("minidoodle_slots_deleted_total"); got != 0 {
		t.Errorf("slots deleted changed by %v, want 0", got)
	}
	if got := delta("minidoodle_meetings_viewed_total"); got != 0 {
		t.Errorf("meetings viewed changed by %v, want 0", got)
	}
	if got := delta("minidoodle_meetings_get_seconds"); got != 1 {
		t.Errorf("get timer changed by %v, want 1", got)
	}
}

func TestHTTPMetricsUseRouteTemplatesAndCountStatuses(t *testing.T) {
	requireDocker(t)
	user := newUser(t)
	before, _ := scrape(t)

	call(t, http.MethodGet, "/api/v1/slots/"+uuid.NewString(), &user, nil)
	call(t, http.MethodGet, "/api/v1/slots/"+uuid.NewString(), &user, nil)
	call(t, http.MethodGet, "/no/such/path", nil, nil)
	call(t, http.MethodPut, "/api/v1/slots", &user, nil)
	after, _ := scrape(t)

	for name, tc := range map[string]struct {
		labels map[string]string
		want   float64
	}{
		"slot not found": {map[string]string{"method": "GET", "status": "404", "outcome": "CLIENT_ERROR", "uri": "/api/v1/slots/{slotId}"}, 2},
		"unknown path":   {map[string]string{"method": "GET", "status": "404", "uri": "/**"}, 1},
		"wrong method":   {map[string]string{"method": "PUT", "status": "405", "uri": "UNKNOWN"}, 1},
	} {
		if got := requestCount(after, tc.labels) - requestCount(before, tc.labels); got != tc.want {
			t.Errorf("%s: %v requests, want %v", name, got, tc.want)
		}
	}

	uuidPattern := regexp.MustCompile(`[0-9a-f]{8}-[0-9a-f]{4}-`)
	for _, metric := range after["http_server_requests_seconds"].GetMetric() {
		for _, pair := range metric.GetLabel() {
			if pair.GetName() == "uri" && uuidPattern.MatchString(pair.GetValue()) {
				t.Errorf("the uri label holds an id: %s", pair.GetValue())
			}
		}
	}
}
