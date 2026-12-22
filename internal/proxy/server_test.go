package proxy

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"local-account-router/internal/config"
)

func TestRequestBodyLimit(t *testing.T) {
	const limit = 8
	for _, tc := range []struct {
		name   string
		length int64
		body   string
		want   int
	}{
		{"exact", limit, "12345678", 200},
		{"chunked exact", -1, "12345678", 200},
		{"declared too large", limit + 1, "", 413},
		{"chunked too large", -1, "123456789", 413},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server, err := New(config.Config{Failover: config.FailoverConfig{MaxBodyBytes: limit}})
			if err != nil {
				t.Fatal(err)
			}
			req := httptest.NewRequest(http.MethodPost, responsesPath, strings.NewReader(tc.body))
			req.ContentLength = tc.length
			w := httptest.NewRecorder()
			if tc.want == http.StatusOK {
				body, err := readBody(w, req, limit)
				if err != nil || string(body) != tc.body {
					t.Fatalf("body = %q, err = %v", body, err)
				}
				return
			}
			server.ServeHTTP(w, req)
			if w.Code != tc.want || !strings.Contains(w.Body.String(), "failover.max_body_bytes (8 bytes)") {
				t.Fatalf("got %d %q", w.Code, w.Body.String())
			}
			if logs := server.StatusSnapshot().Logs; len(logs) != 1 || logs[0].Outcome != "request_rejected" || logs[0].Account != "" {
				t.Fatalf("unexpected logs: %+v", logs)
			}
		})
	}
}

func TestResponsesWebSocketFallback(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/codex/responses" || r.Header.Get("Upgrade") != "" {
			t.Errorf("unexpected upstream request: %s %s", r.Method, r.URL.Path)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, "data: ok\n\n")
	}))
	defer upstream.Close()
	server, err := New(config.Config{
		Upstream: config.UpstreamConfig{BaseURL: upstream.URL, ResponsesPath: "/codex/responses"},
		Failover: config.FailoverConfig{MaxBodyBytes: 1024},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := server.AddAccount("A", "", "test-token"); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		path, upgrade string
		status        int
	}{
		{responsesPath, "websocket", 426},
		{responsesPath, "WebSocket", 426},
		{responsesPath, "", 404},
		{imagesPath, "websocket", 404},
	} {
		r := httptest.NewRequest(http.MethodGet, tc.path, nil)
		if tc.upgrade != "" {
			r.Header.Set("Connection", "keep-alive, Upgrade")
			r.Header.Set("Upgrade", tc.upgrade)
		}
		w := httptest.NewRecorder()
		server.ServeHTTP(w, r)
		if w.Code != tc.status {
			t.Errorf("GET %s upgrade %q: got %d, want %d", tc.path, tc.upgrade, w.Code, tc.status)
		}
	}
	if got := server.StatusSnapshot(); len(got.Logs) != 0 || got.CurrentAccount != "A" || got.Cycle != 0 {
		t.Fatal("probe affected proxy logs or routing")
	}
	w := httptest.NewRecorder()
	server.ServeHTTP(w, httptest.NewRequest(http.MethodPost, responsesPath, strings.NewReader(`{"stream":true}`)))
	if w.Code != http.StatusOK || !w.Flushed || w.Body.String() != "data: ok\n\n" {
		t.Fatalf("HTTP fallback failed: %d %q", w.Code, w.Body.String())
	}
}

func TestRemoveAccountRemovesRuntimeState(t *testing.T) {
	server, err := New(config.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := server.AddAccount("A", "a@example.test", "token-a"); err != nil {
		t.Fatal(err)
	}
	if err := server.AddAccount("B", "b@example.test", "token-b"); err != nil {
		t.Fatal(err)
	}
	if err := server.RemoveAccount("A"); err != nil {
		t.Fatal(err)
	}
	snapshot := server.StatusSnapshot()
	if len(snapshot.Accounts) != 1 || snapshot.Accounts[0].ID != "B" {
		t.Fatalf("unexpected accounts after removal: %+v", snapshot.Accounts)
	}
	if err := server.RemoveAccount("A"); err == nil {
		t.Fatal("expected removing an unknown account to fail")
	}
}

func TestServerFailsOver429AndStreamsResponse(t *testing.T) {
	previousA, hadA := os.LookupEnv("ROUTER_TEST_A")
	previousB, hadB := os.LookupEnv("ROUTER_TEST_B")
	t.Cleanup(func() {
		if hadA {
			_ = os.Setenv("ROUTER_TEST_A", previousA)
		} else {
			_ = os.Unsetenv("ROUTER_TEST_A")
		}
		if hadB {
			_ = os.Setenv("ROUTER_TEST_B", previousB)
		} else {
			_ = os.Unsetenv("ROUTER_TEST_B")
		}
	})
	_ = os.Setenv("ROUTER_TEST_A", "token-a")
	_ = os.Setenv("ROUTER_TEST_B", "token-b")

	var calls int
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if calls == 1 {
			if got := r.Header.Get("Authorization"); got != "Bearer token-a" {
				t.Fatalf("first request authorization = %q", got)
			}
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = io.WriteString(w, "rate limited")
			return
		}
		if got := r.Header.Get("Authorization"); got != "Bearer token-b" {
			t.Fatalf("second request authorization = %q", got)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, "data: first\n\n")
	}))
	defer upstream.Close()

	cfg := config.Config{
		Listen:   config.ListenConfig{Host: "127.0.0.1", Port: 8787},
		Upstream: config.UpstreamConfig{BaseURL: upstream.URL, ResponsesPath: "/responses"},
		Accounts: []config.Account{{ID: "A", TokenEnv: "ROUTER_TEST_A"}, {ID: "B", TokenEnv: "ROUTER_TEST_B"}},
		Failover: config.FailoverConfig{MaxHopsPerRequest: 1, MaxBodyBytes: 1024},
	}
	server, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}

	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "http://router.local/v1/responses", strings.NewReader(`{"input":"hello","stream":true}`))
	server.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200, body=%q", recorder.Code, recorder.Body.String())
	}
	if got := recorder.Body.String(); got != "data: first\n\n" {
		t.Fatalf("body = %q", got)
	}
}

func TestServerForwardsImageGenerationEndpoint(t *testing.T) {
	previous, had := os.LookupEnv("ROUTER_IMAGE_TOKEN")
	t.Cleanup(func() {
		if had {
			_ = os.Setenv("ROUTER_IMAGE_TOKEN", previous)
		} else {
			_ = os.Unsetenv("ROUTER_IMAGE_TOKEN")
		}
	})
	_ = os.Setenv("ROUTER_IMAGE_TOKEN", "image-token")
	var gotPath, gotBody, gotAuth string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		body, _ := io.ReadAll(r.Body)
		gotBody = string(body)
		gotAuth = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"created":1,"data":[{"url":"https://example.test/image.png"}]}`)
	}))
	defer upstream.Close()
	cfg := config.Config{
		Listen:   config.ListenConfig{Host: "127.0.0.1", Port: 8787},
		Upstream: config.UpstreamConfig{BaseURL: upstream.URL, ResponsesPath: "/responses", ImagesPath: "/images/generations"},
		Accounts: []config.Account{{ID: "image", TokenEnv: "ROUTER_IMAGE_TOKEN"}},
		Failover: config.FailoverConfig{MaxHopsPerRequest: 0, MaxBodyBytes: 1024},
	}
	server, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	recorder := httptest.NewRecorder()
	requestBody := `{"prompt":"a tree","size":"1024x1024"}`
	request := httptest.NewRequest(http.MethodPost, "http://router.local/v1/images/generations", strings.NewReader(requestBody))
	server.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body=%q", recorder.Code, recorder.Body.String())
	}
	if gotPath != "/images/generations" {
		t.Fatalf("upstream path = %q", gotPath)
	}
	if gotBody != requestBody {
		t.Fatalf("body = %q", gotBody)
	}
	if gotAuth != "Bearer image-token" {
		t.Fatalf("authorization = %q", gotAuth)
	}
}
