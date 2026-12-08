package boardmock

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestHandlerUsesLocalFixtures(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "greenhouse-descriptions.json"), []byte(`{"jobs":[]}`), 0600); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(Handler(dir))
	defer server.Close()
	for _, tc := range []struct {
		path   string
		status int
	}{
		{"/v1/boards/greenhouse/jobs", http.StatusOK},
		{"/posting-api/job-board/ashby", http.StatusServiceUnavailable},
		{"/unknown", http.StatusNotFound},
		{"/v1/boards/other/jobs", http.StatusNotFound},
	} {
		response, err := server.Client().Get(server.URL + tc.path)
		if err != nil {
			t.Fatal(err)
		}
		response.Body.Close()
		if response.StatusCode != tc.status {
			t.Errorf("%s: got %d, want %d", tc.path, response.StatusCode, tc.status)
		}
	}
}

func TestCapturedDescriptionsProduceProviderShapes(t *testing.T) {
	server := httptest.NewServer(Handler("../../testdata/board_snapshots"))
	defer server.Close()
	for _, path := range []string{"/v1/boards/greenhouse/jobs", "/posting-api/job-board/ashby"} {
		response, err := server.Client().Get(server.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		var body struct {
			Jobs []map[string]any `json:"jobs"`
		}
		err = json.NewDecoder(response.Body).Decode(&body)
		response.Body.Close()
		if err != nil || response.StatusCode != http.StatusOK || len(body.Jobs) == 0 || response.Header.Get("X-Job-Agent-Fixture") != "synthetic-projection" {
			t.Fatalf("%s: status=%d jobs=%d error=%v", path, response.StatusCode, len(body.Jobs), err)
		}
		if body.Jobs[0]["id"] == "" || body.Jobs[0]["title"] == "" {
			t.Fatalf("%s: missing identity or title", path)
		}
	}
}

func TestInvalidAndOversizedFixturesFail(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "greenhouse-descriptions.json")
	handler := Handler(dir)
	for _, fixture := range [][]byte{[]byte(`{"jobs":null}`), bytes.Repeat([]byte("x"), (8<<20)+1)} {
		if err := os.WriteFile(path, fixture, 0600); err != nil {
			t.Fatal(err)
		}
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/v1/boards/greenhouse/jobs", nil))
		if response.Code != http.StatusInternalServerError {
			t.Fatalf("got status %d", response.Code)
		}
	}
}

func TestSimulatedProviderFailures(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "greenhouse-descriptions.json"), []byte(`{"jobs":[]}`), 0600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		value  string
		status int
		retry  string
	}{{"429", 429, "60"}, {"500", 500, ""}, {"bad", 400, ""}} {
		response := httptest.NewRecorder()
		Handler(dir).ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/v1/boards/greenhouse/jobs?fixture_status="+tc.value, nil))
		if response.Code != tc.status || response.Header().Get("Retry-After") != tc.retry {
			t.Errorf("%s status %d retry %q", tc.value, response.Code, response.Header().Get("Retry-After"))
		}
	}
}
