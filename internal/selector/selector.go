package selector

import (
	"errors"
	"sync"
)

var ErrNoAvailableAccounts = errors.New("no available accounts")

type accountState struct {
	id           string
	blockedCycle uint64
	blocked      bool
	disabled     bool
}

type Selector struct {
	mu       sync.Mutex
	accounts []accountState
	current  int
	cycle    uint64
}

type AccountSnapshot struct {
	ID       string `json:"id"`
	Blocked  bool   `json:"blocked"`
	Disabled bool   `json:"disabled"`
	Current  bool   `json:"current"`
}

func New(ids []string) (*Selector, error) {
	accounts := make([]accountState, len(ids))
	for i, id := range ids {
		accounts[i] = accountState{id: id}
	}
	return &Selector{accounts: accounts}, nil
}

func (s *Selector) Add(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, account := range s.accounts {
		if account.id == id {
			return nil
		}
	}
	s.accounts = append(s.accounts, accountState{id: id})
	return nil
}

// Remove deletes an account from the rotation.
func (s *Selector) Remove(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	index := -1
	for i, account := range s.accounts {
		if account.id == id {
			index = i
			break
		}
	}
	if index < 0 {
		return false
	}
	currentID := ""
	if s.current >= 0 && s.current < len(s.accounts) {
		currentID = s.accounts[s.current].id
	}
	s.accounts = append(s.accounts[:index], s.accounts[index+1:]...)
	if len(s.accounts) == 0 {
		s.current = 0
		return true
	}
	if currentID != "" && currentID != id {
		for i, account := range s.accounts {
			if account.id == currentID {
				s.current = i
				return true
			}
		}
	}
	if index >= len(s.accounts) {
		index = len(s.accounts) - 1
	}
	s.current = index
	return true
}

func (s *Selector) Select() (index int, id string, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.selectLocked()
}

func (s *Selector) selectLocked() (int, string, error) {
	if len(s.accounts) == 0 {
		return 0, "", ErrNoAvailableAccounts
	}

	for pass := 0; pass < 2; pass++ {
		for offset := 0; offset < len(s.accounts); offset++ {
			index := (s.current + offset) % len(s.accounts)
			account := s.accounts[index]
			if !account.disabled && !account.blocked {
				s.current = index
				return index, account.id, nil
			}
		}
		if pass == 0 {
			if s.anyEnabledLocked() {
				s.cycle++
				for i := range s.accounts {
					s.accounts[i].blocked = false
				}
				s.current = 0
				continue
			}
		}
	}
	return 0, "", ErrNoAvailableAccounts
}

func (s *Selector) MarkQuota(index int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if index < 0 || index >= len(s.accounts) || s.accounts[index].disabled {
		return
	}
	s.accounts[index].blockedCycle = s.cycle
	s.accounts[index].blocked = true
	s.current = (index + 1) % len(s.accounts)
}

func (s *Selector) Disable(index int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if index < 0 || index >= len(s.accounts) {
		return
	}
	s.accounts[index].disabled = true
	s.accounts[index].blockedCycle = s.cycle
	s.accounts[index].blocked = true
	s.current = (index + 1) % len(s.accounts)
}

// Enable clears a permanent disable after the account has been re-authenticated.
func (s *Selector) Enable(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for index := range s.accounts {
		if s.accounts[index].id != id {
			continue
		}
		s.accounts[index].disabled = false
		s.accounts[index].blocked = false
		s.accounts[index].blockedCycle = 0
		s.current = index
		return true
	}
	return false
}

func (s *Selector) Force(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for index := range s.accounts {
		if s.accounts[index].id != id || s.accounts[index].disabled {
			continue
		}
		s.accounts[index].blocked = false
		s.current = index
		return true
	}
	return false
}

func (s *Selector) Reorder(ids []string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(ids) != len(s.accounts) {
		return errors.New("account order does not contain every account")
	}
	byID := make(map[string]accountState, len(s.accounts))
	for _, account := range s.accounts {
		byID[account.id] = account
	}
	ordered := make([]accountState, 0, len(ids))
	seen := make(map[string]struct{}, len(ids))
	for _, id := range ids {
		account, ok := byID[id]
		if !ok {
			return errors.New("unknown account in order")
		}
		if _, ok := seen[id]; ok {
			return errors.New("duplicate account in order")
		}
		seen[id] = struct{}{}
		ordered = append(ordered, account)
	}
	currentID := ""
	if s.current >= 0 && s.current < len(s.accounts) {
		currentID = s.accounts[s.current].id
	}
	s.accounts = ordered
	for index, account := range s.accounts {
		if account.id == currentID {
			s.current = index
			break
		}
	}
	return nil
}

func (s *Selector) anyEnabledLocked() bool {
	for _, account := range s.accounts {
		if !account.disabled {
			return true
		}
	}
	return false
}

func (s *Selector) Snapshot() (cycle uint64, current string, disabled []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	cycle = s.cycle
	if s.current < len(s.accounts) {
		current = s.accounts[s.current].id
	}
	for _, account := range s.accounts {
		if account.disabled {
			disabled = append(disabled, account.id)
		}
	}
	return cycle, current, disabled
}

func (s *Selector) AccountSnapshots() (uint64, []AccountSnapshot) {
	s.mu.Lock()
	defer s.mu.Unlock()
	accounts := make([]AccountSnapshot, len(s.accounts))
	for index, account := range s.accounts {
		accounts[index] = AccountSnapshot{
			ID:       account.id,
			Blocked:  account.blocked,
			Disabled: account.disabled,
			Current:  index == s.current,
		}
	}
	return s.cycle, accounts
}
