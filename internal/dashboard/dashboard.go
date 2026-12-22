package dashboard

import (
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"net/http"

	"local-account-router/internal/config"
	"local-account-router/internal/proxy"
)

//go:embed web/index.html web/styles.css web/app.js
var embeddedFiles embed.FS

type Dashboard struct {
	cfg    config.Config
	router *proxy.Server
	assets fs.FS
	auth   interface {
		StartURL(string) (string, error)
		ReorderAccounts([]string) error
		RemoveAccount(string) error
	}
}

func New(cfg config.Config, router *proxy.Server, auth interface {
	StartURL(string) (string, error)
	ReorderAccounts([]string) error
	RemoveAccount(string) error
}) (*Dashboard, error) {
	assets, err := fs.Sub(embeddedFiles, "web")
	if err != nil {
		return nil, err
	}
	return &Dashboard{cfg: cfg, router: router, assets: assets, auth: auth}, nil
}

func (d *Dashboard) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch r.URL.Path {
	case "/", "/index.html":
		d.serveAsset(w, "index.html", "text/html; charset=utf-8")
	case "/styles.css":
		d.serveAsset(w, "styles.css", "text/css; charset=utf-8")
	case "/app.js":
		d.serveAsset(w, "app.js", "application/javascript; charset=utf-8")
	case "/api/status":
		d.writeStatus(w)
	case "/api/quota":
		d.writeQuota(w, r)
	case "/api/logs":
		d.writeLogs(w)
	case "/api/auth/start":
		d.startAuth(w, r)
	case "/api/accounts/force":
		d.forceAccount(w, r)
	case "/api/accounts/reorder":
		d.reorderAccounts(w, r)
	case "/api/accounts/remove":
		d.removeAccount(w, r)
	default:
		http.NotFound(w, r)
	}
}

func (d *Dashboard) startAuth(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	if d.auth == nil {
		http.Error(w, "OAuth is unavailable", http.StatusServiceUnavailable)
		return
	}
	loginURL, err := d.auth.StartURL(r.URL.Query().Get("account_id"))
	if err != nil {
		http.Error(w, "Could not create OAuth login", http.StatusInternalServerError)
		return
	}
	d.writeJSON(w, struct {
		AuthorizationURL string `json:"authorization_url"`
	}{AuthorizationURL: loginURL})
}

func (d *Dashboard) forceAccount(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	var payload struct {
		ID string `json:"id"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&payload); err != nil {
		http.Error(w, "invalid account request", http.StatusBadRequest)
		return
	}
	if err := d.router.ForceAccount(payload.ID); err != nil {
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	d.writeJSON(w, d.snapshot())
}

func (d *Dashboard) reorderAccounts(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	var payload struct {
		IDs []string `json:"ids"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&payload); err != nil {
		http.Error(w, "invalid account order", http.StatusBadRequest)
		return
	}
	if err := d.auth.ReorderAccounts(payload.IDs); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	d.writeJSON(w, d.snapshot())
}

func (d *Dashboard) removeAccount(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	if d.auth == nil {
		http.Error(w, "account management is unavailable", http.StatusServiceUnavailable)
		return
	}
	var payload struct {
		ID string `json:"id"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&payload); err != nil || payload.ID == "" {
		http.Error(w, "invalid account request", http.StatusBadRequest)
		return
	}
	if err := d.auth.RemoveAccount(payload.ID); err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}
	d.writeJSON(w, d.snapshot())
}

func (d *Dashboard) serveAsset(w http.ResponseWriter, name, contentType string) {
	data, err := fs.ReadFile(d.assets, name)
	if err != nil {
		http.Error(w, "asset not found", http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

type statusResponse struct {
	Endpoint string                `json:"endpoint"`
	Provider providerResponse      `json:"provider"`
	Cycle    uint64                `json:"cycle"`
	Current  string                `json:"current_account"`
	Accounts []proxy.AccountStatus `json:"accounts"`
	Logs     []proxy.LogEntry      `json:"logs"`
}

type providerResponse struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Connected bool   `json:"connected"`
}

func (d *Dashboard) snapshot() statusResponse {
	snapshot := d.router.StatusSnapshot()
	return statusResponse{
		Endpoint: fmt.Sprintf("http://%s:%d/v1/responses", d.cfg.Listen.Host, d.cfg.Listen.Port),
		Provider: providerResponse{ID: "codex", Name: "OpenAI Codex", Connected: true},
		Cycle:    snapshot.Cycle,
		Current:  snapshot.CurrentAccount,
		Accounts: snapshot.Accounts,
		Logs:     snapshot.Logs,
	}
}

func (d *Dashboard) writeStatus(w http.ResponseWriter) {
	d.writeJSON(w, d.snapshot())
}

func (d *Dashboard) writeQuota(w http.ResponseWriter, r *http.Request) {
	snapshot := d.snapshot()
	quotas := d.router.FetchQuota(r.Context())
	telemetryAvailable := false
	for _, quota := range quotas {
		if quota.Error == "" && (quota.Primary != nil || quota.Secondary != nil) {
			telemetryAvailable = true
			break
		}
	}
	d.writeJSON(w, struct {
		TelemetryAvailable bool                  `json:"telemetry_available"`
		Message            string                `json:"message"`
		Cycle              uint64                `json:"cycle"`
		CurrentAccount     string                `json:"current_account"`
		Accounts           []proxy.AccountStatus `json:"accounts"`
		Quotas             []proxy.QuotaStatus   `json:"quotas"`
	}{
		TelemetryAvailable: telemetryAvailable,
		Message:            "Live quota from the Codex usage endpoint.",
		Cycle:              snapshot.Cycle,
		CurrentAccount:     snapshot.Current,
		Accounts:           snapshot.Accounts,
		Quotas:             quotas,
	})
}

func (d *Dashboard) writeLogs(w http.ResponseWriter) {
	d.writeJSON(w, struct {
		Logs []proxy.LogEntry `json:"logs"`
	}{Logs: d.router.StatusSnapshot().Logs})
}

func (d *Dashboard) writeJSON(w http.ResponseWriter, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	if err := json.NewEncoder(w).Encode(value); err != nil {
		return
	}
}
