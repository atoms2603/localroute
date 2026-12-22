package proxy

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"local-account-router/internal/config"
	"local-account-router/internal/selector"
)

const (
	responsesPath = "/v1/responses"
	imagesPath    = "/v1/images/generations"
	maxErrorBytes = int64(1 << 20)
	maxLogEntries = 50
)

type Server struct {
	cfg             config.Config
	selector        *selector.Selector
	client          *http.Client
	quotaClient     *http.Client
	accountsMu      sync.RWMutex
	runtimeAccounts []config.Account
	tokens          map[string]string
	logsMu          sync.RWMutex
	logs            []LogEntry
}

type LogEntry struct {
	Time      time.Time `json:"time"`
	Status    int       `json:"status"`
	Account   string    `json:"account"`
	Target    string    `json:"target"`
	LatencyMs int64     `json:"latency_ms"`
	Attempts  int       `json:"attempts"`
	Outcome   string    `json:"outcome"`
}

type AccountStatus struct {
	ID              string `json:"id"`
	Email           string `json:"email,omitempty"`
	TokenConfigured bool   `json:"token_configured"`
	Blocked         bool   `json:"blocked"`
	Disabled        bool   `json:"disabled"`
	Current         bool   `json:"current"`
}

type StatusSnapshot struct {
	Cycle          uint64          `json:"cycle"`
	CurrentAccount string          `json:"current_account"`
	Accounts       []AccountStatus `json:"accounts"`
	Logs           []LogEntry      `json:"logs"`
}

type QuotaWindow struct {
	UsedPercent        float64   `json:"used_percent"`
	LimitWindowSeconds int64     `json:"limit_window_seconds"`
	ResetAfterSeconds  int64     `json:"reset_after_seconds"`
	ResetAt            time.Time `json:"reset_at"`
}

type QuotaStatus struct {
	ID           string       `json:"id"`
	Email        string       `json:"email,omitempty"`
	PlanType     string       `json:"plan_type,omitempty"`
	Allowed      bool         `json:"allowed"`
	LimitReached bool         `json:"limit_reached"`
	Primary      *QuotaWindow `json:"primary_window,omitempty"`
	Secondary    *QuotaWindow `json:"secondary_window,omitempty"`
	Error        string       `json:"error,omitempty"`
	FetchedAt    time.Time    `json:"fetched_at"`
}

func New(cfg config.Config) (*Server, error) {
	ids := make([]string, len(cfg.Accounts))
	for i, account := range cfg.Accounts {
		ids[i] = account.ID
	}
	sel, err := selector.New(ids)
	if err != nil {
		return nil, err
	}
	return &Server{
		cfg:         cfg,
		selector:    sel,
		client:      &http.Client{},
		quotaClient: &http.Client{Timeout: 15 * time.Second},
		tokens:      make(map[string]string),
	}, nil
}

func (s *Server) FetchQuota(ctx context.Context) []QuotaStatus {
	accounts := s.allAccounts()
	results := make([]QuotaStatus, 0, len(accounts))
	for _, account := range accounts {
		result := QuotaStatus{ID: account.ID, Email: account.Email, FetchedAt: time.Now().UTC()}
		token, ok := s.tokenFor(account)
		if !ok || strings.TrimSpace(token) == "" {
			result.Error = "token unavailable"
			results = append(results, result)
			continue
		}
		request, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://chatgpt.com/backend-api/wham/usage", nil)
		if err != nil {
			result.Error = "could not create quota request"
			results = append(results, result)
			continue
		}
		request.Header.Set("Authorization", "Bearer "+token)
		request.Header.Set("Originator", "codex_cli_rs")
		request.Header.Set("Accept", "application/json")
		response, err := s.quotaClient.Do(request)
		if err != nil {
			result.Error = "quota request failed"
			results = append(results, result)
			continue
		}
		body, readErr := io.ReadAll(io.LimitReader(response.Body, 2<<20))
		response.Body.Close()
		if readErr != nil {
			result.Error = "quota response could not be read"
			results = append(results, result)
			continue
		}
		if response.StatusCode < 200 || response.StatusCode >= 300 {
			result.Error = fmt.Sprintf("quota HTTP %d", response.StatusCode)
			results = append(results, result)
			continue
		}
		var payload struct {
			Email     string `json:"email"`
			PlanType  string `json:"plan_type"`
			RateLimit struct {
				Allowed      bool `json:"allowed"`
				LimitReached bool `json:"limit_reached"`
				Primary      *struct {
					UsedPercent        float64 `json:"used_percent"`
					LimitWindowSeconds int64   `json:"limit_window_seconds"`
					ResetAfterSeconds  int64   `json:"reset_after_seconds"`
					ResetAt            int64   `json:"reset_at"`
				} `json:"primary_window"`
				Secondary *struct {
					UsedPercent        float64 `json:"used_percent"`
					LimitWindowSeconds int64   `json:"limit_window_seconds"`
					ResetAfterSeconds  int64   `json:"reset_after_seconds"`
					ResetAt            int64   `json:"reset_at"`
				} `json:"secondary_window"`
			} `json:"rate_limit"`
		}
		if err := json.Unmarshal(body, &payload); err != nil {
			result.Error = "invalid quota response"
			results = append(results, result)
			continue
		}
		result.Email = payload.Email
		result.PlanType = payload.PlanType
		result.Allowed = payload.RateLimit.Allowed
		result.LimitReached = payload.RateLimit.LimitReached
		if payload.RateLimit.Primary != nil {
			result.Primary = quotaWindow(payload.RateLimit.Primary.UsedPercent, payload.RateLimit.Primary.LimitWindowSeconds, payload.RateLimit.Primary.ResetAfterSeconds, payload.RateLimit.Primary.ResetAt)
		}
		if payload.RateLimit.Secondary != nil {
			result.Secondary = quotaWindow(payload.RateLimit.Secondary.UsedPercent, payload.RateLimit.Secondary.LimitWindowSeconds, payload.RateLimit.Secondary.ResetAfterSeconds, payload.RateLimit.Secondary.ResetAt)
		}
		results = append(results, result)
	}
	return results
}

func quotaWindow(used float64, window, resetAfter, resetAt int64) *QuotaWindow {
	return &QuotaWindow{UsedPercent: used, LimitWindowSeconds: window, ResetAfterSeconds: resetAfter, ResetAt: time.Unix(resetAt, 0).UTC()}
}

func (s *Server) AddAccount(id, email, token string) error {
	if strings.TrimSpace(id) == "" || strings.TrimSpace(token) == "" {
		return fmt.Errorf("account id and token are required")
	}
	s.accountsMu.Lock()
	for index := range s.cfg.Accounts {
		if s.cfg.Accounts[index].ID == id {
			s.tokens[id] = token
			s.accountsMu.Unlock()
			s.selector.Enable(id)
			return nil
		}
	}
	for index := range s.runtimeAccounts {
		if s.runtimeAccounts[index].ID == id {
			s.runtimeAccounts[index].Email = email
			s.tokens[id] = token
			s.accountsMu.Unlock()
			s.selector.Enable(id)
			return nil
		}
	}
	s.runtimeAccounts = append(s.runtimeAccounts, config.Account{ID: id, Email: email})
	s.tokens[id] = token
	s.accountsMu.Unlock()
	return s.selector.Add(id)
}

func (s *Server) RemoveAccount(id string) error {
	s.accountsMu.Lock()
	found := false
	filtered := s.cfg.Accounts[:0]
	for _, account := range s.cfg.Accounts {
		if account.ID == id {
			found = true
			continue
		}
		filtered = append(filtered, account)
	}
	s.cfg.Accounts = filtered
	filteredRuntime := s.runtimeAccounts[:0]
	for _, account := range s.runtimeAccounts {
		if account.ID == id {
			found = true
			continue
		}
		filteredRuntime = append(filteredRuntime, account)
	}
	s.runtimeAccounts = filteredRuntime
	delete(s.tokens, id)
	s.accountsMu.Unlock()
	if !found || !s.selector.Remove(id) {
		return fmt.Errorf("account %q not found", id)
	}
	return nil
}

func (s *Server) ForceAccount(id string) error {
	if !s.selector.Force(id) {
		return fmt.Errorf("account %q is unavailable or disabled", id)
	}
	return nil
}

func (s *Server) ReorderAccounts(ids []string) error {
	s.accountsMu.Lock()
	defer s.accountsMu.Unlock()
	all := make([]config.Account, 0, len(s.cfg.Accounts)+len(s.runtimeAccounts))
	all = append(all, s.cfg.Accounts...)
	all = append(all, s.runtimeAccounts...)
	if len(ids) != len(all) {
		return fmt.Errorf("account order does not contain every account")
	}
	byID := make(map[string]config.Account, len(all))
	for _, account := range all {
		byID[account.ID] = account
	}
	ordered := make([]config.Account, 0, len(ids))
	seen := make(map[string]struct{}, len(ids))
	for _, id := range ids {
		account, ok := byID[id]
		if !ok {
			return fmt.Errorf("unknown account %q", id)
		}
		if _, ok := seen[id]; ok {
			return fmt.Errorf("duplicate account %q", id)
		}
		seen[id] = struct{}{}
		ordered = append(ordered, account)
	}
	cfgIDs := make(map[string]struct{}, len(s.cfg.Accounts))
	for _, account := range s.cfg.Accounts {
		cfgIDs[account.ID] = struct{}{}
	}
	s.cfg.Accounts = s.cfg.Accounts[:0]
	s.runtimeAccounts = s.runtimeAccounts[:0]
	for _, account := range ordered {
		if _, ok := cfgIDs[account.ID]; ok {
			s.cfg.Accounts = append(s.cfg.Accounts, account)
		} else {
			s.runtimeAccounts = append(s.runtimeAccounts, account)
		}
	}
	return s.selector.Reorder(ids)
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	// Codex treats 426 during the WebSocket handshake as a signal to use
	// HTTP streaming. Reject the probe before selecting an account.
	if r.URL.Path == responsesPath && r.Method == http.MethodGet &&
		strings.EqualFold(strings.TrimSpace(r.Header.Get("Upgrade")), "websocket") {
		w.Header().Set("Cache-Control", "no-store")
		http.Error(w, "Use POST /v1/responses with HTTP streaming", http.StatusUpgradeRequired)
		return
	}
	if r.Method != http.MethodPost || (r.URL.Path != responsesPath && r.URL.Path != imagesPath) {
		http.NotFound(w, r)
		return
	}

	limit := s.cfg.Failover.MaxBodyBytes
	body, err := readBody(w, r, limit)
	if err != nil {
		status, message := http.StatusBadRequest, "could not read request body"
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			status = http.StatusRequestEntityTooLarge
			message = fmt.Sprintf("LocalRoute request body exceeds failover.max_body_bytes (%d bytes)", limit)
		}
		http.Error(w, message, status)
		s.recordLog(LogEntry{Time: time.Now().UTC(), Status: status, Target: r.URL.Path, Outcome: "request_rejected"})
		return
	}

	started := time.Now()
	logTime := s.startLog(r.URL.Path)
	maxAttempts := s.cfg.Failover.MaxHopsPerRequest + 1
	for attempt := 0; attempt < maxAttempts; attempt++ {
		index, accountID, selectErr := s.selector.Select()
		if selectErr != nil {
			http.Error(w, "no available account", http.StatusServiceUnavailable)
			s.finishLog(logTime, http.StatusServiceUnavailable, "", r.URL.Path, time.Since(started), attempt+1, "no_account")
			return
		}
		s.updateLog(logTime, LogEntry{Time: logTime, Account: accountID, Target: r.URL.Path, Attempts: attempt + 1, Outcome: "streaming"})

		account, accountOK := s.accountAt(index)
		if !accountOK {
			http.Error(w, "account state unavailable", http.StatusServiceUnavailable)
			return
		}
		token, ok := s.tokenFor(account)
		if !ok || strings.TrimSpace(token) == "" {
			s.selector.Disable(index)
			log.Printf("account=%s disabled because its token environment variable is missing", accountID)
			if attempt+1 < maxAttempts {
				continue
			}
			http.Error(w, "account token is unavailable", http.StatusServiceUnavailable)
			s.finishLog(logTime, http.StatusServiceUnavailable, accountID, r.URL.Path, time.Since(started), attempt+1, "token_missing")
			return
		}

		response, requestErr := s.forward(r.Context(), r, body, token)
		if requestErr != nil {
			if r.Context().Err() != nil {
				return
			}
			log.Printf("account=%s upstream request failed: %v", accountID, requestErr)
			http.Error(w, "upstream request failed", http.StatusBadGateway)
			s.finishLog(logTime, http.StatusBadGateway, accountID, r.URL.Path, time.Since(started), attempt+1, "upstream_error")
			return
		}

		decision := classify(response.StatusCode)
		if decision == decisionNone {
			s.streamResponse(w, response)
			s.finishLog(logTime, response.StatusCode, accountID, r.URL.Path, time.Since(started), attempt+1, "streamed")
			return
		}

		responseBody := readErrorBody(response.Body)
		response.Body.Close()
		if attempt+1 >= maxAttempts {
			writeBufferedResponse(w, response, responseBody)
			s.finishLog(logTime, response.StatusCode, accountID, r.URL.Path, time.Since(started), attempt+1, "failover_exhausted")
			return
		}

		if decision == decisionUnauthorized {
			s.selector.Disable(index)
			log.Printf("account=%s disabled after upstream status=%d", accountID, response.StatusCode)
		} else {
			s.selector.MarkQuota(index)
			log.Printf("account=%s advanced after upstream status=%d", accountID, response.StatusCode)
		}
	}
}

func (s *Server) StatusSnapshot() StatusSnapshot {
	cycle, selected := s.selector.AccountSnapshots()
	configuredAccounts := s.allAccounts()
	accounts := make([]AccountStatus, len(configuredAccounts))
	for index, configured := range configuredAccounts {
		state := selected[index]
		accounts[index] = AccountStatus{
			ID:              configured.ID,
			Email:           configured.Email,
			TokenConfigured: s.hasToken(configured),
			Blocked:         state.Blocked,
			Disabled:        state.Disabled,
			Current:         state.Current,
		}
	}

	s.logsMu.RLock()
	logs := append([]LogEntry(nil), s.logs...)
	s.logsMu.RUnlock()
	return StatusSnapshot{Cycle: cycle, CurrentAccount: currentAccount(accounts), Accounts: accounts, Logs: logs}
}

func (s *Server) allAccounts() []config.Account {
	s.accountsMu.RLock()
	defer s.accountsMu.RUnlock()
	accounts := make([]config.Account, 0, len(s.cfg.Accounts)+len(s.runtimeAccounts))
	accounts = append(accounts, s.cfg.Accounts...)
	accounts = append(accounts, s.runtimeAccounts...)
	return accounts
}

func (s *Server) accountAt(index int) (config.Account, bool) {
	accounts := s.allAccounts()
	if index < 0 || index >= len(accounts) {
		return config.Account{}, false
	}
	return accounts[index], true
}

func (s *Server) tokenFor(account config.Account) (string, bool) {
	s.accountsMu.RLock()
	token, ok := s.tokens[account.ID]
	s.accountsMu.RUnlock()
	if ok {
		return token, true
	}
	if account.TokenEnv == "" {
		return "", false
	}
	return os.LookupEnv(account.TokenEnv)
}

func (s *Server) hasToken(account config.Account) bool {
	token, ok := s.tokenFor(account)
	return ok && strings.TrimSpace(token) != ""
}

func currentAccount(accounts []AccountStatus) string {
	for _, account := range accounts {
		if account.Current {
			return account.ID
		}
	}
	return ""
}

func (s *Server) recordLog(entry LogEntry) {
	s.logsMu.Lock()
	defer s.logsMu.Unlock()
	s.logs = append(s.logs, entry)
	if len(s.logs) > maxLogEntries {
		s.logs = s.logs[len(s.logs)-maxLogEntries:]
	}
}

func (s *Server) startLog(target string) time.Time {
	stamp := time.Now().UTC()
	s.recordLog(LogEntry{Time: stamp, Target: target, Attempts: 1, Outcome: "streaming"})
	return stamp
}

func (s *Server) updateLog(stamp time.Time, entry LogEntry) {
	s.logsMu.Lock()
	defer s.logsMu.Unlock()
	for index := range s.logs {
		if s.logs[index].Time.Equal(stamp) {
			s.logs[index] = entry
			return
		}
	}
}

func (s *Server) finishLog(stamp time.Time, status int, account, target string, latency time.Duration, attempts int, outcome string) {
	s.updateLog(stamp, LogEntry{Time: stamp, Status: status, Account: account, Target: target, LatencyMs: latency.Milliseconds(), Attempts: attempts, Outcome: outcome})
}

func readBody(w http.ResponseWriter, r *http.Request, maxBytes int64) ([]byte, error) {
	if r.ContentLength > maxBytes {
		return nil, &http.MaxBytesError{Limit: maxBytes}
	}
	// Enforce the limit while reading too, including chunked requests.
	return io.ReadAll(http.MaxBytesReader(w, r.Body, maxBytes))
}

func (s *Server) forward(ctx context.Context, incoming *http.Request, body []byte, token string) (*http.Response, error) {
	upstreamPath := s.cfg.Upstream.ResponsesPath
	if incoming.URL.Path == imagesPath {
		upstreamPath = s.cfg.Upstream.ImagesPath
	}
	target, err := upstreamURL(s.cfg.Upstream.BaseURL, upstreamPath, incoming.URL.RawQuery)
	if err != nil {
		return nil, err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, target.String(), bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	copyRequestHeaders(request.Header, incoming.Header)
	request.Header.Set("Authorization", "Bearer "+token)
	request.Header.Set("Originator", "codex_cli_rs")
	if accountID := chatGPTAccountID(token); accountID != "" {
		request.Header.Set("ChatGPT-Account-ID", accountID)
	}
	return s.client.Do(request)
}

// chatGPTAccountID extracts the optional account identifier from a JWT access
// token. It is only used to construct the upstream header and is never logged
// or persisted separately.
func chatGPTAccountID(token string) string {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return ""
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return ""
	}
	var claims map[string]any
	if err := json.Unmarshal(payload, &claims); err != nil {
		return ""
	}
	if namespace, ok := claims["https://api.openai.com/auth"].(map[string]any); ok {
		if id, ok := namespace["chatgpt_account_id"].(string); ok {
			return strings.TrimSpace(id)
		}
	}
	if id, ok := claims["account_id"].(string); ok {
		return strings.TrimSpace(id)
	}
	return ""
}

func upstreamURL(baseURL, responsePath, rawQuery string) (*url.URL, error) {
	base, err := url.Parse(baseURL)
	if err != nil {
		return nil, err
	}
	base.Path = strings.TrimRight(base.Path, "/") + "/" + strings.TrimLeft(responsePath, "/")
	base.RawQuery = rawQuery
	return base, nil
}

var hopByHopHeaders = map[string]struct{}{
	"Connection":          {},
	"Keep-Alive":          {},
	"Proxy-Authenticate":  {},
	"Proxy-Authorization": {},
	"Te":                  {},
	"Trailer":             {},
	"Transfer-Encoding":   {},
	"Upgrade":             {},
	"Authorization":       {},
}

func copyRequestHeaders(destination, source http.Header) {
	for key, values := range source {
		if _, skip := hopByHopHeaders[http.CanonicalHeaderKey(key)]; skip {
			continue
		}
		for _, value := range values {
			destination.Add(key, value)
		}
	}
}

func copyResponseHeaders(destination, source http.Header) {
	for key, values := range source {
		if _, skip := hopByHopHeaders[http.CanonicalHeaderKey(key)]; skip {
			continue
		}
		for _, value := range values {
			destination.Add(key, value)
		}
	}
}

type decision uint8

const (
	decisionNone decision = iota
	decisionUnauthorized
	decisionQuota
)

func classify(status int) decision {
	switch status {
	case http.StatusUnauthorized:
		return decisionUnauthorized
	case http.StatusForbidden, http.StatusTooManyRequests:
		return decisionQuota
	default:
		return decisionNone
	}
}

func (s *Server) streamResponse(w http.ResponseWriter, response *http.Response) {
	defer response.Body.Close()
	copyResponseHeaders(w.Header(), response.Header)
	w.WriteHeader(response.StatusCode)
	flusher, canFlush := w.(http.Flusher)
	buffer := make([]byte, 32*1024)
	for {
		read, err := response.Body.Read(buffer)
		if read > 0 {
			if _, writeErr := w.Write(buffer[:read]); writeErr != nil {
				return
			}
			if canFlush {
				flusher.Flush()
			}
		}
		if err != nil {
			return
		}
	}
}

func readErrorBody(body io.Reader) []byte {
	data, err := io.ReadAll(io.LimitReader(body, maxErrorBytes))
	if err != nil {
		return []byte("upstream error")
	}
	return data
}

func writeBufferedResponse(w http.ResponseWriter, response *http.Response, body []byte) {
	copyResponseHeaders(w.Header(), response.Header)
	w.WriteHeader(response.StatusCode)
	_, _ = w.Write(body)
}
