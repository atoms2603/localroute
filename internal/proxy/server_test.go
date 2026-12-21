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
