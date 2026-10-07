package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestStopEntrySendsOnlyEnd(t *testing.T) {
	var gotMethod, gotPath string
	var gotBody map[string]any

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotMethod, gotPath = r.Method, r.URL.Path
		json.NewDecoder(r.Body).Decode(&gotBody)
		w.Write([]byte(`{"data":{"id":"e1","start":"2026-07-15T13:00:00Z","end":"2026-07-15T14:00:00Z"}}`))
	}))
	defer server.Close()

	end := time.Date(2026, 7, 15, 14, 0, 0, 0, time.UTC)
	if _, err := newClient(server.URL, "t").stopEntry("org", "e1", end); err != nil {
		t.Fatal(err)
	}
	if gotMethod != http.MethodPut {
		t.Errorf("method = %s, want PUT", gotMethod)
	}
	if gotPath != "/v1/organizations/org/time-entries/e1" {
		t.Errorf("path = %q", gotPath)
	}
	if len(gotBody) != 1 || gotBody["end"] != "2026-07-15T14:00:00Z" {
		t.Errorf("body = %v, want only a UTC end", gotBody)
	}
}

func TestActiveEntryHandlesNull(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Write([]byte(`{"data":null}`))
	}))
	defer server.Close()

	entry, err := newClient(server.URL, "t").activeEntry()
	if err != nil {
		t.Fatal(err)
	}
	if entry != nil {
		t.Errorf("no running timer should decode to nil, got %+v", entry)
	}
}

func TestClientSurfacesAPIErrors(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, `{"message":"API resource not found"}`, http.StatusNotFound)
	}))
	defer server.Close()

	_, err := newClient(server.URL, "t").projects("org")
	if err == nil || !strings.Contains(err.Error(), "API resource not found") {
		t.Fatalf("error should quote the API message, got %v", err)
	}
}

func TestActiveEntryTreats404AsIdle(t *testing.T) {
	// Solidtime answers 404 when no timer runs. Propagating that as an error
	// used to break status, stop and toggle whenever nothing was tracking.
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, `{"message":"No active time entry"}`, http.StatusNotFound)
	}))
	defer server.Close()

	entry, err := newClient(server.URL, "t").activeEntry()
	if err != nil {
		t.Fatalf("404 should mean idle, got error: %v", err)
	}
	if entry != nil {
		t.Errorf("expected nil entry, got %+v", entry)
	}
}

func TestActiveEntryPropagatesRealErrors(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, `{"message":"Unauthenticated"}`, http.StatusUnauthorized)
	}))
	defer server.Close()

	if _, err := newClient(server.URL, "t").activeEntry(); err == nil {
		t.Fatal("a 401 must not be swallowed as idle")
	}
}

func TestListAllFetchesEveryPage(t *testing.T) {
	// Projects, clients, tasks and tags are served 15 per page and ignore
	// `limit`; reading one page used to drop everything after the 15th.
	var pages []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		page := r.URL.Query().Get("page")
		pages = append(pages, page)
		fmt.Fprintf(w, `{"data":[{"id":"p%s","name":"Project %s"}],"meta":{"current_page":%s,"last_page":3}}`, page, page, page)
	}))
	defer server.Close()

	projects, err := newClient(server.URL, "t").projects("org")
	if err != nil {
		t.Fatal(err)
	}
	if len(projects) != 3 || projects[2].ID != "p3" {
		t.Errorf("projects = %+v", projects)
	}
	if strings.Join(pages, ",") != "1,2,3" {
		t.Errorf("pages requested = %v", pages)
	}
}

func TestTimeEntriesPaginates(t *testing.T) {
	const total = 1203
	var offsets []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
		limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		offsets = append(offsets, r.URL.Query().Get("offset"))
		var data []string
		for i := offset; i < min(offset+limit, total); i++ {
			data = append(data, fmt.Sprintf(`{"id":"e%d","start":"2026-01-15T09:00:00Z"}`, i))
		}
		fmt.Fprintf(w, `{"data":[%s],"meta":{"total":%d}}`, strings.Join(data, ","), total)
	}))
	defer server.Close()

	entries, err := newClient(server.URL, "t").timeEntries("org", nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != total || entries[total-1].ID != "e1202" {
		t.Errorf("got %d entries", len(entries))
	}
	if strings.Join(offsets, ",") != "0,500,1000" {
		t.Errorf("offsets = %v", offsets)
	}
}

func TestValidationErrorsArePreserved(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnprocessableEntity)
		io.WriteString(w, `{"message":"The end field must be a date after or equal to start.","errors":{"end":["The end field must be a date after or equal to start."]}}`)
	}))
	defer server.Close()

	_, err := newClient(server.URL, "t").createEntry("org", map[string]any{})
	var apiErr *APIError
	if !errors.As(err, &apiErr) {
		t.Fatalf("want *APIError, got %T %v", err, err)
	}
	if apiErr.Status != 422 || len(apiErr.Fields["end"]) != 1 {
		t.Errorf("apiErr = %+v", apiErr)
	}
	if !strings.Contains(err.Error(), "end: The end field") {
		t.Errorf("message should name the field: %v", err)
	}
	if exit, code := classify(err); exit != exitFailure || code != "validation" {
		t.Errorf("classify = %d %s", exit, code)
	}
}

func TestSolidtimeErrorKeyIsKept(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		io.WriteString(w, `{"error":true,"key":"overlapping_time_entry","message":"Overlapping time entry"}`)
	}))
	defer server.Close()

	_, err := newClient(server.URL, "t").createEntry("org", map[string]any{})
	if _, code := classify(err); code != "overlapping_time_entry" {
		t.Errorf("code = %s (%v)", code, err)
	}
}

func TestRateLimitIsRetried(t *testing.T) {
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls++
		if calls < 3 {
			w.Header().Set("Retry-After", "7")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		io.WriteString(w, `{"data":{"id":"u1"}}`)
	}))
	defer server.Close()

	client := newClient(server.URL, "t")
	var waits []time.Duration
	client.sleep = func(d time.Duration) { waits = append(waits, d) }
	if _, err := client.me(); err != nil {
		t.Fatal(err)
	}
	if calls != 3 || len(waits) != 2 || waits[0] != 7*time.Second {
		t.Errorf("calls = %d, waits = %v", calls, waits)
	}
}

func TestErrorsNeverContainTheToken(t *testing.T) {
	const secret = "secret-token-value"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, `{"message":"Unauthenticated."}`, http.StatusUnauthorized)
	}))
	_, httpErr := newClient(server.URL, secret).me()
	server.Close()
	// A closed server exercises the transport error path too.
	_, netErr := newClient(server.URL, secret).me()

	for _, err := range []error{httpErr, netErr} {
		if err == nil || strings.Contains(err.Error(), secret) {
			t.Errorf("error leaks or is missing: %v", err)
		}
		var buf bytes.Buffer
		reportError(&buf, err, true)
		if strings.Contains(buf.String(), secret) {
			t.Errorf("JSON error leaks the token: %s", buf.String())
		}
	}
}
