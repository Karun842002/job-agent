package boardpoll

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"karun.tech/jobagent/internal/boardmock"
)

func TestBoardKeyMatchesRegistryContract(t *testing.T) {
	for _, key := range []string{"example.co", "a..b", "board_1", strings.Repeat("a", 200)} {
		if !validKey(key) {
			t.Errorf("valid key rejected: %q", key)
		}
	}
	for _, key := range []string{"", ".", "..", "../example", "a/b", "a%2fb", strings.Repeat("a", 201)} {
		if validKey(key) {
			t.Errorf("invalid key accepted: %q", key)
		}
	}
}

func TestLocalSources(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "greenhouse-descriptions.json"), []byte(`{"jobs":[{"title":"Example","location":"London","description":"Example"}]}`), 0600); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(boardmock.Handler(dir))
	defer server.Close()
	got, err := (Mock{BaseURL: server.URL}).Fetch(context.Background(), "greenhouse", "greenhouse")
	if err != nil || got.Mode != "mock" {
		t.Fatalf("mock: %#v %v", got, err)
	}
	if _, err = (Mock{BaseURL: "https://example.com"}).Fetch(context.Background(), "greenhouse", "example"); err == nil {
		t.Fatal("external mock accepted")
	}
	if err = os.Mkdir(filepath.Join(dir, "greenhouse"), 0700); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(dir, "greenhouse", "example.json"), []byte(`{"jobs":[]}`), 0600); err != nil {
		t.Fatal(err)
	}
	got, err = (Cached{Dir: dir}).Fetch(context.Background(), "greenhouse", "example")
	if err != nil || got.Mode != "cached" {
		t.Fatalf("cached: %#v %v", got, err)
	}
	for _, key := range []string{"../example", "missing"} {
		if _, err = (Cached{Dir: dir}).Fetch(context.Background(), "greenhouse", key); err == nil {
			t.Fatalf("accepted %q", key)
		}
	}
}

func TestValidateRejectsPartialJobs(t *testing.T) {
	for _, input := range []string{`{}`, `{"jobs":null}`, `{"jobs":[null]}`, `{"jobs":[{"title":"Engineer"}]}`, `{"jobs":[{"title":"Engineer","id":"bad"}]}`, `{"jobs":[{"title":"Engineer","id":0}]}`} {
		if err := validate("greenhouse", "example", []byte(input)); err == nil {
			t.Errorf("accepted %s", input)
		}
	}
	if err := validate("greenhouse", "example", []byte(`{"jobs":[]}`)); err != nil {
		t.Fatal(err)
	}
}

func TestValidateRejectsIncompleteOrDuplicateListings(t *testing.T) {
	cases := []struct{ provider, data string }{
		{"greenhouse", `{"jobs":[{"id":1,"title":"Engineer"},{"id":1,"title":"Engineer"}]}`},
		{"greenhouse", `{"jobs":[{"id":1,"title":"Engineer","content":42}]}`},
		{"ashby", `{"jobs":[{"id":"a","title":"Engineer"}]}`},
		{"ashby", `{"jobs":[{"id":"a","title":"Engineer","isListed":true},{"id":"a","title":"Engineer","isListed":true}]}`},
		{"ashby", `{"jobs":[{"id":"a","title":"Engineer","isListed":true,"location":{}}]}`},
	}
	for _, tc := range cases {
		if err := validate(tc.provider, "test", []byte(tc.data)); !errors.Is(err, ErrInvalidBoard) {
			t.Errorf("%s %s: error=%v", tc.provider, tc.data, err)
		}
	}
	if err := validate("ashby", "test", []byte(`{"jobs":[{"title":"Unlisted","isListed":false}]}`)); err != nil {
		t.Fatalf("unlisted job: %v", err)
	}
}

func TestMockRateLimitCarriesRetryTime(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "greenhouse-descriptions.json"), []byte(`{"jobs":[]}`), 0600); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(boardmock.Handler(dir))
	defer server.Close()
	before := time.Now()
	_, err := (Mock{BaseURL: server.URL + "?fixture_status=429"}).Fetch(context.Background(), "greenhouse", "greenhouse")
	var providerError *ProviderError
	if !errors.As(err, &providerError) || providerError.Status != 429 || providerError.RetryAfter.Before(before.Add(59*time.Second)) {
		t.Fatalf("rate limit: %v", err)
	}
}

func TestMockDoesNotFollowRedirects(t *testing.T) {
	var reached atomic.Bool
	external := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { reached.Store(true); w.WriteHeader(http.StatusOK) }))
	defer external.Close()
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, external.URL, http.StatusFound) }))
	defer mock.Close()
	_, err := (Mock{BaseURL: mock.URL}).Fetch(context.Background(), "greenhouse", "greenhouse")
	if err == nil || reached.Load() {
		t.Fatalf("redirect followed or accepted: error=%v reached=%t", err, reached.Load())
	}
}

func TestMockIgnoresProxyEnvironment(t *testing.T) {
	var reached atomic.Bool
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reached.Store(true)
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer proxy.Close()
	t.Setenv("HTTP_PROXY", proxy.URL)
	t.Setenv("NO_PROXY", "")
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "greenhouse-descriptions.json"), []byte(`{"jobs":[]}`), 0600); err != nil {
		t.Fatal(err)
	}
	mock := httptest.NewServer(boardmock.Handler(dir))
	defer mock.Close()
	if _, err := (Mock{BaseURL: mock.URL}).Fetch(context.Background(), "greenhouse", "greenhouse"); err != nil {
		t.Fatal(err)
	}
	if reached.Load() {
		t.Fatal("mock request reached proxy")
	}
}

func TestMockCancelledContextDoesNotReachProvider(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { calls.Add(1); w.WriteHeader(http.StatusOK) }))
	defer server.Close()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := (Mock{BaseURL: server.URL}).Fetch(ctx, "greenhouse", "example"); !errors.Is(err, context.Canceled) {
		t.Fatalf("error=%v", err)
	}
	if calls.Load() != 0 {
		t.Fatalf("calls=%d", calls.Load())
	}
}

func TestHTMLBoardRequiresSeparateTriage(t *testing.T) {
	if err := validate("greenhouse", "example", []byte("<!DOCTYPE html><html><body>Dynamic</body></html>")); !errors.Is(err, ErrDynamicBoard) {
		t.Fatalf("error=%v", err)
	}
}
