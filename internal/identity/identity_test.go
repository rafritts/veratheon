package identity

import (
	"bytes"
	"strings"
	"testing"

	"github.com/rafritts/veratheon-tyrant/internal/obs"
)

const ws = "7b0c3f7e-1a2b-4c3d-8e9f-0123456789ab"

func signer(t *testing.T, fill byte) *PATSigner {
	t.Helper()
	s, err := NewPATSigner(bytes.Repeat([]byte{fill}, 32))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestPATRoundTrip(t *testing.T) {
	s := signer(t, 1)
	token, hash, err := s.Issue(ws)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(token, "vth_pat_") || strings.Count(token, "_") != 4 {
		t.Fatalf("unexpected shape: %s", token)
	}
	got, err := s.Parse("  " + token + "\n")
	if err != nil {
		t.Fatal(err)
	}
	if got.WorkspaceID != ws || got.Hash != hash {
		t.Fatalf("got %+v", got)
	}
	other, _, _ := s.Issue(ws)
	if other == token {
		t.Fatal("two PATs must differ")
	}
}

func TestPATRejections(t *testing.T) {
	s := signer(t, 1)
	token, _, _ := s.Issue(ws)
	parts := strings.Split(token, "_")

	flip := func(s string) string {
		c := byte('a')
		if s[0] == 'a' {
			c = 'b'
		}
		return string(c) + s[1:]
	}
	swapped := "vth_pat_" + strings.Repeat("0", 32) + "_" + parts[3] + "_" + parts[4]

	cases := map[string]string{
		"empty":             "",
		"wrong prefix":      "ghp_" + token,
		"changed secret":    strings.Join([]string{parts[0], parts[1], parts[2], flip(parts[3]), parts[4]}, "_"),
		"changed mac":       strings.Join([]string{parts[0], parts[1], parts[2], parts[3], flip(parts[4])}, "_"),
		"another workspace": swapped,
		"missing part":      strings.Join(parts[:4], "_"),
		"extra part":        token + "_x",
		"upper-case id":     strings.Replace(token, parts[2], strings.ToUpper(parts[2]), 1),
		"other signer":      func() string { t, _, _ := signer(t, 2).Issue(ws); return t }(),
	}
	for name, tok := range cases {
		if _, err := s.Parse(tok); obs.CodeOf(err) != obs.BadCredential {
			t.Errorf("%s: want bad_credential, got %v", name, err)
		}
	}
}

func TestSignerRefusesAShortKey(t *testing.T) {
	if _, err := NewPATSigner([]byte("short")); err == nil {
		t.Fatal("a short key must be refused")
	}
}

func TestIssueRefusesANonUUID(t *testing.T) {
	if _, _, err := signer(t, 1).Issue("../../etc"); err == nil {
		t.Fatal("a workspace id that is not a UUID must be refused")
	}
}

func TestCodeRoundTrip(t *testing.T) {
	display, hash, err := NewCode()
	if err != nil {
		t.Fatal(err)
	}
	if len(display) != 9 || display[4] != '-' {
		t.Fatalf("unexpected shape: %s", display)
	}
	for _, c := range strings.ReplaceAll(display, "-", "") {
		if !strings.ContainsRune(codeAlphabet, c) {
			t.Fatalf("character %q is not in the alphabet", c)
		}
	}
	for _, typed := range []string{display, strings.ToLower(display), strings.ReplaceAll(display, "-", ""), " " + display[:4] + " " + display[5:] + " "} {
		got, err := HashCode(typed)
		if err != nil || got != hash {
			t.Errorf("%q should be read as the same code: %v", typed, err)
		}
	}
}

func TestCodeRejections(t *testing.T) {
	for _, bad := range []string{"", "A1B2-C3D", "A1B2-C3D4E", "O0O0-I1I1", "A1B2;C3D4", "'; DROP--"} {
		if _, err := HashCode(bad); obs.CodeOf(err) != obs.BadCredential {
			t.Errorf("%q: want bad_credential, got %v", bad, err)
		}
	}
}
