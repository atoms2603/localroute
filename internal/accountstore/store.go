package accountstore

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"

	"local-account-router/internal/securestore"
)

type StoredAccount struct {
	ID           string `json:"id"`
	Email        string `json:"email,omitempty"`
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token,omitempty"`
}

type Store struct {
	path     string
	mu       sync.RWMutex
	accounts []StoredAccount
}

func Open(path string) (*Store, error) {
	store := &Store{path: path}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return store, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read account store: %w", err)
	}
	plain, err := securestore.Unprotect(data)
	if err != nil {
		return nil, fmt.Errorf("decrypt account store: %w", err)
	}
	if err := json.Unmarshal(plain, &store.accounts); err != nil {
		return nil, fmt.Errorf("parse account store: %w", err)
	}
	return store, nil
}

func (s *Store) List() []StoredAccount {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return append([]StoredAccount(nil), s.accounts...)
}

func (s *Store) Add(account StoredAccount) error {
	if account.ID == "" || account.AccessToken == "" {
		return errors.New("account id and access token are required")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for index, existing := range s.accounts {
		if existing.ID == account.ID {
			s.accounts[index] = account
			return s.saveLocked()
		}
	}
	s.accounts = append(s.accounts, account)
	return s.saveLocked()
}

func (s *Store) Remove(id string) (StoredAccount, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for index, account := range s.accounts {
		if account.ID != id {
			continue
		}
		original := s.accounts
		remaining := make([]StoredAccount, 0, len(original)-1)
		remaining = append(remaining, original[:index]...)
		remaining = append(remaining, original[index+1:]...)
		s.accounts = remaining
		if err := s.saveLocked(); err != nil {
			s.accounts = original
			return account, err
		}
		return account, nil
	}
	return StoredAccount{}, fmt.Errorf("account %q not found", id)
}

func (s *Store) Reorder(ids []string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(ids) != len(s.accounts) {
		return errors.New("account order does not contain every account")
	}
	byID := make(map[string]StoredAccount, len(s.accounts))
	for _, account := range s.accounts {
		byID[account.ID] = account
	}
	ordered := make([]StoredAccount, 0, len(ids))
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
	s.accounts = ordered
	return s.saveLocked()
}

func (s *Store) saveLocked() error {
	plain, err := json.Marshal(s.accounts)
	if err != nil {
		return err
	}
	encrypted, err := securestore.Protect(plain)
	if err != nil {
		return fmt.Errorf("encrypt account store: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0700); err != nil {
		return err
	}
	temporary := s.path + ".tmp"
	if err := os.WriteFile(temporary, encrypted, 0600); err != nil {
		return err
	}
	if err := os.Rename(temporary, s.path); err != nil {
		_ = os.Remove(temporary)
		return err
	}
	return nil
}
