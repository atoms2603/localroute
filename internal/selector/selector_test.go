package selector

import "testing"

func TestSelectorKeepsCurrentAccountUntilQuota(t *testing.T) {
	s, err := New([]string{"A", "B", "C"})
	if err != nil {
		t.Fatal(err)
	}

	assertSelected(t, s, "A")
	assertSelected(t, s, "A")
	s.MarkQuota(0)
	assertSelected(t, s, "B")
	assertSelected(t, s, "B")

	// A is available again, but remains blocked until the cycle completes.
	s.MarkQuota(1)
	assertSelected(t, s, "C")
	s.MarkQuota(2)
	assertSelected(t, s, "A")
}

func TestSelectorDisablesUnauthorizedAccount(t *testing.T) {
	s, err := New([]string{"A", "B"})
	if err != nil {
		t.Fatal(err)
	}
	s.Disable(0)
	assertSelected(t, s, "B")
	s.Disable(1)
	if _, _, err := s.Select(); err != ErrNoAvailableAccounts {
		t.Fatalf("expected no available accounts, got %v", err)
	}
}

func TestSelectorRemoveKeepsCurrentAccountAndAdvancesWhenCurrentRemoved(t *testing.T) {
	s, err := New([]string{"A", "B", "C"})
	if err != nil {
		t.Fatal(err)
	}
	assertSelected(t, s, "A")
	if !s.Remove("B") {
		t.Fatal("expected B to be removed")
	}
	assertSelected(t, s, "A")
	if !s.Remove("A") {
		t.Fatal("expected A to be removed")
	}
	assertSelected(t, s, "C")
	if s.Remove("missing") {
		t.Fatal("expected missing account removal to fail")
	}
}

func assertSelected(t *testing.T, s *Selector, want string) {
	t.Helper()
	_, got, err := s.Select()
	if err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Fatalf("selected %q, want %q", got, want)
	}
}
