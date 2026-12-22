package identity

import (
	"net/http"
	"strings"
	"testing"
	"time"
)

const (
	devSecret     = "developer-secret-0123456789abcdef-0123"
	supportSecret = "support-secret-0123456789abcdef-012345"
	workspaceA    = "0f8fad5b-d9cb-469f-a165-70867728950e"
	workspaceB    = "7c9e6679-7425-40de-944b-e07fc1f90ae7"
)

func TestNewHatchChecksTheSecrets(t *testing.T) {
	cases := []struct {
		name      string
		dev, sup  string
		ok, open  bool
		supported bool
	}{
		{"neither", "", "", true, false, false},
		{"developer only", devSecret, "", true, true, false},
		{"support only", "", supportSecret, true, true, true},
		{"both", devSecret, supportSecret, true, true, true},
		{"short developer", "short", supportSecret, false, false, false},
		{"short support", devSecret, strings.Repeat("s", 31), false, false, false},
		{"equal", devSecret, devSecret, false, false, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			h, err := NewHatch(c.dev, c.sup)
			if (err == nil) != c.ok {
				t.Fatalf("err = %v, want ok=%v", err, c.ok)
			}
			if h.Open() != c.open || h.SupportOpen() != c.supported {
				t.Fatalf("open=%v support=%v", h.Open(), h.SupportOpen())
			}
		})
	}
}

func header(v string) http.Header {
	h := http.Header{}
	if v != "" {
		h.Set(DeveloperHeader, v)
	}
	return h
}

func TestCheckTellsTheCredentials(t *testing.T) {
	h, err := NewHatch(devSecret, supportSecret)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	token, err := h.IssueToken("0123456789abcdef", workspaceA, now.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	clock := func() time.Time { return now }
	cases := []struct {
		name   string
		value  string
		access Access
		token  bool
	}{
		{"none", "", NoAccess, false},
		{"developer secret", devSecret, ReadAccess, false},
		{"support secret", supportSecret, SupportAccess, false},
		{"support token", token, SupportAccess, true},
		{"wrong value", devSecret + "x", NoAccess, false},
		{"a PAT", "vth_pat_abc", NoAccess, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			p := h.Check(header(c.value), clock)
			if p.Access != c.access || (p.Token != nil) != c.token {
				t.Fatalf("got %+v", p)
			}
		})
	}
	// Without the hatch every header is nothing, even a real secret.
	var closed Hatch
	if p := closed.Check(header(devSecret), clock); p.Access != NoAccess || closed.Asked(header(devSecret)) {
		t.Fatalf("a closed hatch opened: %+v", p)
	}
}

func TestSupportTokenRoundTripAndFailures(t *testing.T) {
	h, err := NewHatch(devSecret, supportSecret)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 11, 26, 9, 0, 0, 0, time.UTC)
	lapses := now.Add(2 * time.Hour)
	token, err := h.IssueToken("0123456789abcdef", workspaceA, lapses)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(token, "vth_support_") || !LooksLikeSupportToken(token) {
		t.Fatalf("token shape: %s", token)
	}
	got, err := h.ParseToken(token, now)
	if err != nil {
		t.Fatal(err)
	}
	if got.CheckoutID != "0123456789abcdef" || got.WorkspaceID != workspaceA || !got.LapsesAt.Equal(lapses) {
		t.Fatalf("round trip: %+v", got)
	}

	other, _ := h.IssueToken("0123456789abcdef", workspaceB, lapses)
	if got, _ := h.ParseToken(other, now); got.WorkspaceID == workspaceA {
		t.Fatal("a token for one workspace read as another's")
	}
	if _, err := h.ParseToken(token, lapses); err == nil {
		t.Fatal("a token was accepted at its lapse time")
	}
	if _, err := h.ParseToken(token, lapses.Add(time.Minute)); err == nil {
		t.Fatal("a lapsed token was accepted")
	}

	// Tampering with any part breaks the mac.
	parts := strings.Split(strings.TrimPrefix(token, "vth_support_"), "_")
	tampered := []string{
		"vth_support_" + "fedcba9876543210_" + parts[1] + "_" + parts[2] + "_" + parts[3],
		"vth_support_" + parts[0] + "_" + strings.ReplaceAll(workspaceB, "-", "") + "_" + parts[2] + "_" + parts[3],
		"vth_support_" + parts[0] + "_" + parts[1] + "_" + "9999999999" + "_" + parts[3],
		token[:len(token)-1] + flip(token[len(token)-1:]),
		token + "_x",
	}
	for i, bad := range tampered {
		if _, err := h.ParseToken(bad, now); err == nil {
			t.Errorf("tampered token %d accepted", i)
		}
	}

	// A token is keyed from the support secret: another service's secret
	// does not accept it.
	h2, _ := NewHatch(devSecret, supportSecret+"-other")
	if _, err := h2.ParseToken(token, now); err == nil {
		t.Fatal("a token was accepted under another support secret")
	}
	devOnly, _ := NewHatch(devSecret, "")
	if _, err := devOnly.IssueToken("0123456789abcdef", workspaceA, lapses); err == nil {
		t.Fatal("a token was issued without a support secret")
	}
}

func flip(c string) string {
	if c == "a" {
		return "b"
	}
	return "a"
}
