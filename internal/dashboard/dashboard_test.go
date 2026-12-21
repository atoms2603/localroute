package dashboard

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"local-account-router/internal/config"
	"local-account-router/internal/proxy"
)

func TestDashboardServesUIAndStatusAPI(t *testing.T) {
	cfg := config.Config{
		Listen:   config.ListenConfig{Host: "127.0.0.1", Port: 8787},
		Upstream: config.UpstreamConfig{BaseURL: "https://example.test/v1", ResponsesPath: "/responses"},
		Accounts: []config.Account{{ID: "A", TokenEnv: "DASHBOARD_TEST_A"}},
		Failover: config.FailoverConfig{MaxHopsPerRequest: 1, MaxBodyBytes: 1024},
	}
	router, err := proxy.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	dashboard, err := New(cfg, router, nil)
	if err != nil {
		t.Fatal(err)
	}

	root := httptest.NewRecorder()
	dashboard.ServeHTTP(root, httptest.NewRequest(http.MethodGet, "http://router.local/", nil))
	if root.Code != http.StatusOK || !strings.Contains(root.Body.String(), "Local Account Router") {
		t.Fatalf("unexpected dashboard response: status=%d body=%q", root.Code, root.Body.String())
	}

	status := httptest.NewRecorder()
	dashboard.ServeHTTP(status, httptest.NewRequest(http.MethodGet, "http://router.local/api/status", nil))
	if status.Code != http.StatusOK || !strings.Contains(status.Body.String(), "OpenAI Codex") {
		t.Fatalf("unexpected status response: status=%d body=%q", status.Code, status.Body.String())
	}
}
