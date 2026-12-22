package oauth

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"local-account-router/internal/accountstore"
	"local-account-router/internal/proxy"
)

const (
	authorizeURL = "https://auth.openai.com/oauth/authorize"
	tokenURL     = "https://auth.openai.com/oauth/token"
	callbackURL  = "http://localhost:1455/auth/callback"
	scope        = "openid profile email offline_access"
)

type pendingAuth struct {
	verifier  string
	accountID string
	expiresAt time.Time
}

type Manager struct {
	store     *accountstore.Store
	router    *proxy.Server
	client    *http.Client
	clientID  string
	pendingMu sync.Mutex
	pending   map[string]pendingAuth
}

func New(store *accountstore.Store, router *proxy.Server, clientID string) *Manager {
	return &Manager{
		store:    store,
		router:   router,
		client:   &http.Client{Timeout: 30 * time.Second},
		clientID: clientID,
		pending:  make(map[string]pendingAuth),
	}
}

func (m *Manager) StartURL(accountID string) (string, error) {
	if m.clientID == "" {
		return "", fmt.Errorf("Codex OAuth client metadata is unavailable")
	}
	verifier, err := randomString(32)
	if err != nil {
		return "", err
	}
	state, err := randomString(32)
	if err != nil {
		return "", err
	}
	hash := sha256.Sum256([]byte(verifier))
	challenge := base64.RawURLEncoding.EncodeToString(hash[:])
	m.pendingMu.Lock()
	m.pending[state] = pendingAuth{verifier: verifier, accountID: strings.TrimSpace(accountID), expiresAt: time.Now().Add(10 * time.Minute)}
	for key, auth := range m.pending {
		if time.Now().After(auth.expiresAt) {
			delete(m.pending, key)
		}
	}
	m.pendingMu.Unlock()

	query := url.Values{}
	query.Set("client_id", m.clientID)
	query.Set("redirect_uri", callbackURL)
	query.Set("response_type", "code")
	query.Set("scope", scope)
	query.Set("state", state)
	query.Set("code_challenge", challenge)
	query.Set("code_challenge_method", "S256")
	query.Set("prompt", "select_account")
	query.Set("id_token_add_organizations", "true")
	query.Set("originator", "codex_cli_rs")
	return authorizeURL + "?" + query.Encode(), nil
}

func (m *Manager) ReorderAccounts(ids []string) error {
	if err := m.router.ReorderAccounts(ids); err != nil {
		return err
	}
	return m.store.Reorder(ids)
}

func (m *Manager) RemoveAccount(id string) error {
	account, err := m.store.Remove(strings.TrimSpace(id))
	if err != nil {
		return err
	}
	if err := m.router.RemoveAccount(account.ID); err != nil {
		_ = m.store.Add(account)
		return err
	}
	return nil
}

func (m *Manager) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/auth/callback" {
		http.NotFound(w, r)
		return
	}
	if oauthError := r.URL.Query().Get("error"); oauthError != "" {
		m.renderResult(w, false, "Authentication was cancelled", oauthError)
		return
	}
	code := r.URL.Query().Get("code")
	state := r.URL.Query().Get("state")
	if code == "" || state == "" {
		m.renderResult(w, false, "Authentication failed", "Missing OAuth code or state")
		return
	}
	auth, ok := m.takePending(state)
	if !ok {
		m.renderResult(w, false, "Authentication was not started by localroute", "Start Add account from the localroute dashboard and try again.")
		return
	}

	token, err := m.exchangeCode(r, code, auth.verifier)
	if err != nil {
		m.renderResult(w, false, "Authentication failed", err.Error())
		return
	}
	accountID := auth.accountID
	if accountID == "" {
		accountID = m.nextAccountID()
	}
	email := emailFromIDToken(token.IDToken)
	stored := accountstore.StoredAccount{ID: accountID, Email: email, AccessToken: token.AccessToken, RefreshToken: token.RefreshToken}
	if err := m.store.Add(stored); err != nil {
		m.renderResult(w, false, "Authentication failed", "Could not save the encrypted account store")
		return
	}
	if err := m.router.AddAccount(accountID, email, token.AccessToken); err != nil {
		m.renderResult(w, false, "Authentication failed", err.Error())
		return
	}
	m.renderResult(w, true, "Authentication Successful", "Account "+accountID+" has been added to localroute.")
}

type tokenResponse struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	IDToken      string `json:"id_token"`
}

func (m *Manager) exchangeCode(incoming *http.Request, code, verifier string) (tokenResponse, error) {
	form := url.Values{}
	form.Set("grant_type", "authorization_code")
	form.Set("client_id", m.clientID)
	form.Set("code", code)
	form.Set("redirect_uri", callbackURL)
	form.Set("code_verifier", verifier)
	request, err := http.NewRequestWithContext(incoming.Context(), http.MethodPost, tokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return tokenResponse{}, err
	}
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	response, err := m.client.Do(request)
	if err != nil {
		return tokenResponse{}, fmt.Errorf("token exchange request failed: %w", err)
	}
	defer response.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(response.Body, 1<<20))
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return tokenResponse{}, fmt.Errorf("token exchange returned HTTP %d", response.StatusCode)
	}
	var token tokenResponse
	if err := json.Unmarshal(body, &token); err != nil {
		return tokenResponse{}, fmt.Errorf("invalid token response")
	}
	if token.AccessToken == "" {
		return tokenResponse{}, fmt.Errorf("token response did not include an access token")
	}
	return token, nil
}

func (m *Manager) takePending(state string) (pendingAuth, bool) {
	m.pendingMu.Lock()
	defer m.pendingMu.Unlock()
	auth, ok := m.pending[state]
	if ok {
		delete(m.pending, state)
	}
	if !ok || time.Now().After(auth.expiresAt) {
		return pendingAuth{}, false
	}
	return auth, true
}

func (m *Manager) nextAccountID() string {
	accounts := m.store.List()
	for number := 1; ; number++ {
		candidate := fmt.Sprintf("account-%d", number)
		found := false
		for _, account := range accounts {
			if account.ID == candidate {
				found = true
				break
			}
		}
		if !found {
			return candidate
		}
	}
}

func (m *Manager) renderResult(w http.ResponseWriter, success bool, title, message string) {
	color := "#16c784"
	icon := "✓"
	if !success {
		color = "#d9534f"
		icon = "!"
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = fmt.Fprintf(w, `<!doctype html><html><head><meta charset="utf-8"><title>%s</title><style>body{margin:0;background:#f5f5f5;color:#080808;font:16px Arial,sans-serif;display:grid;place-items:center;min-height:100vh}.card{width:min(390px,calc(100vw - 40px));background:white;border-radius:10px;box-shadow:0 3px 16px #0002;padding:38px 26px;text-align:center}.icon{font-size:54px;color:%s;margin-bottom:14px}.title{font-size:29px;font-weight:700}.message{color:#637083;margin-top:18px;line-height:1.5}.close{margin-top:26px;color:#637083;font-size:13px}</style></head><body><main class="card"><div class="icon">%s</div><div class="title">%s</div><div class="message">%s</div><div class="close" id="close">Closing in 2 seconds...</div></main><script>let n=2;const e=document.getElementById('close');const timer=setInterval(()=>{n--;e.textContent=n>0?'Closing in '+n+' seconds...':'You can close this tab.';if(n<=0){clearInterval(timer);try{window.close()}catch(_){}}},1000)</script></body></html>`, html.EscapeString(title), color, icon, html.EscapeString(title), html.EscapeString(message))
}

func randomString(size int) (string, error) {
	data := make([]byte, size)
	if _, err := rand.Read(data); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(data), nil
}

func emailFromIDToken(idToken string) string {
	parts := strings.Split(idToken, ".")
	if len(parts) < 2 {
		return ""
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return ""
	}
	var claims struct {
		Email string `json:"email"`
	}
	if json.Unmarshal(payload, &claims) != nil {
		return ""
	}
	return claims.Email
}
