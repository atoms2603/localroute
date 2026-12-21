//go:build windows

package securestore

import (
	"bytes"
	"testing"
)

func TestProtectRoundTrip(t *testing.T) {
	original := []byte("localroute test token")
	encrypted, err := Protect(original)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(original, encrypted) {
		t.Fatal("protected data must differ from plaintext")
	}
	decrypted, err := Unprotect(encrypted)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(original, decrypted) {
		t.Fatalf("decrypted data = %q, want %q", decrypted, original)
	}
}
