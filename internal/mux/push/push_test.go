package push

import (
	"crypto/ecdh"
	"crypto/rand"
	"strings"
	"testing"
)

func TestEncryptAndVAPID(t *testing.T) {
	vapid, err := GenerateVAPID()
	if err != nil {
		t.Fatalf("GenerateVAPID: %v", err)
	}
	priv, err := ParseVAPIDPrivate(vapid)
	if err != nil {
		t.Fatalf("ParseVAPIDPrivate: %v", err)
	}
	jwt, err := SignVAPIDJWT("https://push.example.com", "https://github.com/rafritts/veratheon-tyrant", priv, 1900000000)
	if err != nil {
		t.Fatalf("SignVAPIDJWT: %v", err)
	}
	if parts := strings.Split(jwt, "."); len(parts) != 3 {
		t.Fatalf("expected 3 JWT parts, got %d", len(parts))
	}

	uaPriv, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	auth := make([]byte, 16)
	_, _ = rand.Read(auth)
	keys := Keys{P256DH: b64u(uaPriv.PublicKey().Bytes()), Auth: b64u(auth)}

	sealed, err := Encrypt([]byte(`{"title":"hello"}`), keys, nil, nil)
	if err != nil {
		t.Fatalf("Encrypt: %v", err)
	}
	// Header (21) + 65-byte uncompressed pubkey + ciphertext + 1-byte delim + 16-byte GCM tag
	if len(sealed) < 21+65+17 {
		t.Fatalf("sealed payload too short: %d", len(sealed))
	}
	if sealed[20] != 65 {
		t.Fatalf("expected keyid len 65, got %d", sealed[20])
	}
}

func TestSenderPersistence(t *testing.T) {
	dir := t.TempDir()
	s, err := NewSender(Config{ConfigDir: dir, AllowHTTP: true})
	if err != nil {
		t.Fatalf("NewSender: %v", err)
	}
	uaPriv, _ := ecdh.P256().GenerateKey(rand.Reader)
	auth := make([]byte, 16)
	sub := Subscription{
		Endpoint: "https://push.example.com/sub/1",
		Keys:     Keys{P256DH: b64u(uaPriv.PublicKey().Bytes()), Auth: b64u(auth)},
	}
	if res := s.Subscribe(sub); res != "new" {
		t.Fatalf("expected new, got %q", res)
	}
	if res := s.Subscribe(sub); res != "known" {
		t.Fatalf("expected known, got %q", res)
	}
	s2, err := NewSender(Config{ConfigDir: dir, AllowHTTP: true})
	if err != nil {
		t.Fatalf("reload NewSender: %v", err)
	}
	if s2.PublicKey() != s.PublicKey() || s2.Count() != 1 || !s2.Has(sub.Endpoint) {
		t.Fatalf("persisted state mismatch")
	}
}
