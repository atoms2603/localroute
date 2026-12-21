package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"
)

const (
	DefaultHost          = "127.0.0.1"
	DefaultPort          = 8787
	DefaultUpstreamURL   = "https://chatgpt.com/backend-api"
	DefaultResponsesPath = "/codex/responses"
	DefaultImagesPath    = "/codex/images/generations"
	DefaultMaxBodyBytes  = int64(16 << 20)
	DefaultMaxHops       = 1
)

type Config struct {
	Listen   ListenConfig   `json:"listen"`
	Upstream UpstreamConfig `json:"upstream"`
	Accounts []Account      `json:"accounts"`
	Failover FailoverConfig `json:"failover"`
}

type ListenConfig struct {
	Host string `json:"host"`
	Port int    `json:"port"`
}

type UpstreamConfig struct {
	BaseURL       string `json:"base_url"`
	ResponsesPath string `json:"responses_path"`
	ImagesPath    string `json:"images_path"`
}

type Account struct {
	ID       string `json:"id"`
	Email    string `json:"email,omitempty"`
	TokenEnv string `json:"token_env"`
}

type FailoverConfig struct {
	MaxHopsPerRequest int   `json:"max_hops_per_request"`
	MaxBodyBytes      int64 `json:"max_body_bytes"`
}

func Load(path string) (Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Config{}, fmt.Errorf("read config %q: %w", path, err)
	}

	var cfg Config
	decoder := json.NewDecoder(strings.NewReader(string(data)))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&cfg); err != nil {
		return Config{}, fmt.Errorf("parse config %q: %w", path, err)
	}
	cfg.applyDefaults()
	if err := cfg.Validate(); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

func (c *Config) applyDefaults() {
	if c.Listen.Host == "" {
		c.Listen.Host = DefaultHost
	}
	if c.Listen.Port == 0 {
		c.Listen.Port = DefaultPort
	}
	if c.Upstream.BaseURL == "" {
		c.Upstream.BaseURL = DefaultUpstreamURL
	}
	if c.Upstream.ResponsesPath == "" {
		c.Upstream.ResponsesPath = DefaultResponsesPath
	}
	if c.Upstream.ImagesPath == "" {
		c.Upstream.ImagesPath = DefaultImagesPath
	}
	if c.Failover.MaxHopsPerRequest == 0 {
		c.Failover.MaxHopsPerRequest = DefaultMaxHops
	}
	if c.Failover.MaxBodyBytes == 0 {
		c.Failover.MaxBodyBytes = DefaultMaxBodyBytes
	}
}

func (c Config) Validate() error {
	if c.Listen.Host != DefaultHost {
		return fmt.Errorf("listen.host must be %q", DefaultHost)
	}
	if c.Listen.Port < 1 || c.Listen.Port > 65535 {
		return errors.New("listen.port must be between 1 and 65535")
	}
	parsed, err := url.Parse(c.Upstream.BaseURL)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return errors.New("upstream.base_url must be an http or https URL")
	}
	if parsed.User != nil {
		return errors.New("upstream.base_url must not contain credentials")
	}
	if !strings.HasPrefix(c.Upstream.ResponsesPath, "/") {
		return errors.New("upstream.responses_path must start with /")
	}
	if !strings.HasPrefix(c.Upstream.ImagesPath, "/") {
		return errors.New("upstream.images_path must start with /")
	}
	seen := make(map[string]struct{}, len(c.Accounts))
	for i, account := range c.Accounts {
		if strings.TrimSpace(account.ID) == "" {
			return fmt.Errorf("accounts[%d].id is required", i)
		}
		if _, ok := seen[account.ID]; ok {
			return fmt.Errorf("duplicate account id %q", account.ID)
		}
		seen[account.ID] = struct{}{}
		if strings.TrimSpace(account.TokenEnv) == "" {
			return fmt.Errorf("accounts[%d].token_env is required", i)
		}
	}
	if c.Failover.MaxHopsPerRequest < 0 {
		return errors.New("failover.max_hops_per_request must be non-negative")
	}
	if c.Failover.MaxBodyBytes < 1 {
		return errors.New("failover.max_body_bytes must be positive")
	}
	return nil
}
