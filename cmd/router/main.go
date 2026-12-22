package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"local-account-router/internal/accountstore"
	"local-account-router/internal/config"
	"local-account-router/internal/dashboard"
	"local-account-router/internal/oauth"
	"local-account-router/internal/proxy"
)

const version = "0.2.1"

func main() {
	if len(os.Args) < 2 {
		start(nil)
		return
	}
	if strings.HasPrefix(os.Args[1], "-") {
		start(os.Args[1:])
		return
	}

	switch os.Args[1] {
	case "start":
		start(os.Args[2:])
	case "check-config":
		checkConfig(os.Args[2:])
	case "version":
		fmt.Println(version)
	default:
		printUsage()
		os.Exit(2)
	}
}

func start(args []string) {
	args = normalizeArgs(args)
	flags := flag.NewFlagSet("start", flag.ExitOnError)
	configPath := flags.String("config", defaultConfigPath(), "path to router config")
	openDashboard := flags.Bool("open", true, "open the dashboard in the default browser")
	flags.Parse(args)

	if err := ensureConfig(*configPath); err != nil {
		log.Fatalf("prepare config: %v", err)
	}
	cfg := mustLoad(*configPath)
	handler, err := proxy.New(cfg)
	if err != nil {
		log.Fatalf("create router: %v", err)
	}
	storePath := filepath.Join(filepath.Dir(*configPath), "accounts.dat")
	store, err := accountstore.Open(storePath)
	if err != nil {
		log.Fatalf("open account store: %v", err)
	}
	for _, account := range store.List() {
		if err := handler.AddAccount(account.ID, account.Email, account.AccessToken); err != nil {
			log.Printf("could not load account=%s: %v", account.ID, err)
		}
	}
	clientID := loadCodexClientID()
	if clientID == "" {
		log.Printf("Codex OAuth client metadata was not found in %%USERPROFILE%%\\.codex\\auth.json")
	}
	authManager := oauth.New(store, handler, clientID)
	dashboardHandler, err := dashboard.New(cfg, handler, authManager)
	if err != nil {
		log.Fatalf("create dashboard: %v", err)
	}
	mux := http.NewServeMux()
	mux.Handle("/v1/responses", handler)
	mux.Handle("/v1/images/generations", handler)
	mux.Handle("/", dashboardHandler)
	callbackServer := &http.Server{Addr: "127.0.0.1:1455", Handler: authManager}
	callbackListener, callbackErr := net.Listen("tcp", callbackServer.Addr)
	if callbackErr != nil {
		log.Printf("OAuth callback unavailable at http://localhost:1455/auth/callback: %v", callbackErr)
	} else {
		go func() {
			if err := callbackServer.Serve(callbackListener); err != nil && !errors.Is(err, http.ErrServerClosed) {
				log.Printf("OAuth callback server stopped: %v", err)
			}
		}()
	}

	server := &http.Server{
		Addr:              net.JoinHostPort(cfg.Listen.Host, fmt.Sprint(cfg.Listen.Port)),
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = server.Shutdown(shutdownCtx)
		_ = callbackServer.Shutdown(shutdownCtx)
	}()

	listener, err := net.Listen("tcp", server.Addr)
	if err != nil {
		log.Fatalf("listen on %s: %v", server.Addr, err)
	}
	printStartup(cfg, *configPath)
	if *openDashboard {
		openBrowser("http://" + server.Addr + "/")
	}
	if err := server.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatalf("server stopped: %v", err)
	}
}

func printStartup(cfg config.Config, configPath string) {
	base := "http://" + net.JoinHostPort(cfg.Listen.Host, fmt.Sprint(cfg.Listen.Port))
	fmt.Println()
	fmt.Println(`  _                _ ____             _         `)
	fmt.Println(` | |    ___   ___ | |  _ \\ ___  _   _| |_ ___  `)
	fmt.Println(` | |   / _ \\ / _ \\| | |_) / _ \\| | | | __/ _ \\`)
	fmt.Println(` | |__| (_) | (_) | |  _ < (_) | |_| | ||  __/ `)
	fmt.Println(` |_____\\___/ \\___/|_|_| \\_\\___/ \\__,_|\\__\\___| `)
	fmt.Printf("\n  LocalRoute v%s\n", version)
	fmt.Println("  Starting server...")
	fmt.Println()
	fmt.Println("  LocalRoute is running!")
	fmt.Printf("  Dashboard:  %s/\n", base)
	fmt.Printf("  API Base:   %s/v1\n", base)
	fmt.Printf("  Config:     %s\n", configPath)
	fmt.Println()
	fmt.Println("  Point your Codex provider to:")
	fmt.Printf("  %s/v1\n", base)
	fmt.Println()
	fmt.Println("  Press Ctrl+C to stop")
	fmt.Println()
}

func checkConfig(args []string) {
	args = normalizeArgs(args)
	flags := flag.NewFlagSet("check-config", flag.ExitOnError)
	configPath := flags.String("config", defaultConfigPath(), "path to router config")
	flags.Parse(args)
	cfg := mustLoad(*configPath)
	fmt.Printf("valid config: listen=127.0.0.1:%d upstream=%s accounts=%d max_hops=%d\n",
		cfg.Listen.Port, cfg.Upstream.BaseURL, len(cfg.Accounts), cfg.Failover.MaxHopsPerRequest)
}

func mustLoad(path string) config.Config {
	cfg, err := config.Load(path)
	if err != nil {
		log.Fatal(err)
	}
	return cfg
}

func printUsage() {
	fmt.Fprintln(os.Stderr, "usage: localroute [start|check-config|version] [flags]")
}

func normalizeArgs(args []string) []string {
	normalized := make([]string, 0, len(args))
	for _, arg := range args {
		switch arg {
		case "--no-open":
			normalized = append(normalized, "-open=false")
		default:
			if strings.HasPrefix(arg, "--") {
				normalized = append(normalized, "-"+strings.TrimPrefix(arg, "--"))
			} else {
				normalized = append(normalized, arg)
			}
		}
	}
	return normalized
}

func defaultConfigPath() string {
	if appData := os.Getenv("APPDATA"); appData != "" {
		persistent := filepath.Join(appData, "localroute", "router.json")
		if _, err := os.Stat(persistent); err == nil {
			return persistent
		}
	}
	if _, err := os.Stat("router.json"); err == nil {
		return "router.json"
	}
	if appData := os.Getenv("APPDATA"); appData != "" {
		return filepath.Join(appData, "localroute", "router.json")
	}
	return "router.json"
}

func ensureConfig(path string) error {
	if _, err := os.Stat(path); err == nil {
		return nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if dir := filepath.Dir(path); dir != "." {
		if err := os.MkdirAll(dir, 0700); err != nil {
			return err
		}
	}
	defaultConfig := fmt.Sprintf(`{
  "listen": {"host": "127.0.0.1", "port": 8787},
  "upstream": {"base_url": "https://chatgpt.com/backend-api", "responses_path": "/codex/responses", "images_path": "/codex/images/generations"},
  "accounts": [],
  "failover": {"max_hops_per_request": 1, "max_body_bytes": %d}
}
`, config.DefaultMaxBodyBytes)
	return os.WriteFile(path, []byte(defaultConfig), 0600)
}

func openBrowser(address string) {
	if strings.EqualFold(os.Getenv("LOCALROUTE_NO_BROWSER"), "1") {
		return
	}
	if err := exec.Command("rundll32.exe", "url.dll,FileProtocolHandler", address).Start(); err != nil {
		log.Printf("could not open dashboard automatically: %v", err)
	}
}

func loadCodexClientID() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	path := filepath.Join(home, ".codex", "auth.json")
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	var auth struct {
		Tokens struct {
			OAuthProvenance struct {
				ClientID string `json:"client_id"`
			} `json:"oauth_provenance"`
		} `json:"tokens"`
	}
	if json.Unmarshal(data, &auth) != nil {
		return ""
	}
	return strings.TrimSpace(auth.Tokens.OAuthProvenance.ClientID)
}
