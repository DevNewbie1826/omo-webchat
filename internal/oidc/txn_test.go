package oidc

import (
	"encoding/base64"
	"errors"
	"testing"
	"time"
)

func TestSanitizeReturnTo(t *testing.T) {
	tests := []struct {
		raw  string
		want string
	}{
		{"/", "/"},
		{"/chats/abc?pane=2#x", "/chats/abc?pane=2#x"},
		{"/invite/tok-123", "/invite/tok-123"},
		{"", "/"},
		{"chats", "/"},
		{"//evil.example", "/"},
		{"/\\evil.example", "/"},
		{"/\\/evil.example", "/"},
		{"https://evil.example/", "/"},
		{"javascript:alert(1)", "/"},
		{"/ok\r\nSet-Cookie: x=y", "/"},
		{"/\t/evil.example", "/"},
		{"/%2F/evil.example", "/"},
		{"/%5Cevil.example", "/"},
		{"/%252F%252Fevil.example", "/"},
		{"/%0d%0aLocation:%20https://evil.example", "/"},
		{"/a/%zz", "/"},
		{"/" + string(make([]byte, maxReturnToBytes)), "/"},
	}
	for _, tt := range tests {
		if got := SanitizeReturnTo(tt.raw); got != tt.want {
			t.Errorf("SanitizeReturnTo(%q) = %q, want %q", tt.raw, got, tt.want)
		}
	}
}

func TestSealerRoundTripAndRejections(t *testing.T) {
	sealer, err := NewSealer()
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	txn := Txn{State: RandomToken(), Nonce: RandomToken(), Verifier: "v", ReturnTo: "/x", InviteToken: "inv", ExpiresAt: now.Add(10 * time.Minute)}
	name := "th_oidc_" + txn.State[:8]
	sealed, err := sealer.Seal(name, txn)
	if err != nil {
		t.Fatal(err)
	}

	got, err := sealer.Open(name, sealed, now)
	if err != nil || got != txn {
		t.Fatalf("Open = (%+v, %v), want the sealed txn", got, err)
	}
	if _, err := sealer.Open(name, sealed, now.Add(10*time.Minute+time.Second)); !errors.Is(err, ErrTxnExpired) {
		t.Fatalf("Open after expiry error = %v, want ErrTxnExpired", err)
	}
	if _, err := sealer.Open("th_oidc_otherpfx", sealed, now); !errors.Is(err, ErrTxnInvalid) {
		t.Fatalf("Open under another cookie name error = %v, want ErrTxnInvalid", err)
	}
	raw, err := base64.RawURLEncoding.DecodeString(sealed)
	if err != nil {
		t.Fatal(err)
	}
	raw[len(raw)-1] ^= 0x01
	if _, err := sealer.Open(name, base64.RawURLEncoding.EncodeToString(raw), now); !errors.Is(err, ErrTxnInvalid) {
		t.Fatalf("Open of a tampered value error = %v, want ErrTxnInvalid", err)
	}
	for _, malformed := range []string{"", "!!!", "AAAA"} {
		if _, err := sealer.Open(name, malformed, now); !errors.Is(err, ErrTxnInvalid) {
			t.Fatalf("Open(%q) error = %v, want ErrTxnInvalid", malformed, err)
		}
	}
	other, err := NewSealer()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := other.Open(name, sealed, now); !errors.Is(err, ErrTxnInvalid) {
		t.Fatalf("Open with another process key error = %v, want ErrTxnInvalid", err)
	}
}
