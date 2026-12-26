package peers

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestOriginsAndHostOnly(t *testing.T) {
	if got := NormaliseOrigin("my-box.tail.ts.net", 8372); got != "https://my-box.tail.ts.net:8372" {
		t.Fatalf("got %q", got)
	}
	if got := NormaliseOrigin("https://My-Box.Tail.ts.net.:443/", 8372); got != "https://my-box.tail.ts.net" {
		t.Fatalf("got %q", got)
	}
	if got := NormaliseOrigin("https://box.ts.net/path", 8372); got != "" {
		t.Fatalf("expected empty for path, got %q", got)
	}
	if got := CanonicalOrigin("https://box.ts.net:8372"); got != "https://box.ts.net:8372" {
		t.Fatalf("got %q", got)
	}
	if got := CanonicalOrigin("https://BOX.ts.net:8372"); got != "" {
		t.Fatalf("expected empty for non-canonical uppercase, got %q", got)
	}
	if got := HostOnly("LocalHost:8372"); got != "localhost" {
		t.Fatalf("got %q", got)
	}
	if got := HostOnly("[::1]:8372"); got != "[::1]" {
		t.Fatalf("got %q", got)
	}
}

func TestTailscaleOwnedAndSelfNames(t *testing.T) {
	st := &TailscaleStatusData{
		BackendState: "Running",
		Self:         &TailscaleNode{ID: "self1", DNSName: "mac.tail1.ts.net.", UserID: 42},
		CertDomains:  []string{"mac.tail1.ts.net", "evil.other.ts.net"},
		Peer: map[string]TailscaleNode{
			"p1": {ID: "p1", DNSName: "linux.tail1.ts.net.", UserID: 42, Online: true},
			"p2": {ID: "p2", DNSName: "tagged.tail1.ts.net.", UserID: 42, Tags: []string{"tag:server"}, Online: true},
			"p3": {ID: "p3", DNSName: "other.tail1.ts.net.", UserID: 99, Online: true},
			"p4": {ID: "p4", DNSName: "shared.tail1.ts.net.", UserID: 42, AltSharerUserID: 7, Online: true},
		},
	}
	owned := TailscaleOwned(st)
	if len(owned) != 1 || owned[0].DNS != "linux.tail1.ts.net" || !owned[0].Online {
		t.Fatalf("unexpected owned: %+v", owned)
	}
	names := TailscaleSelfNames(st)
	if len(names) != 1 || names[0] != "mac.tail1.ts.net" {
		t.Fatalf("unexpected self names: %+v", names)
	}
}

func TestParseRelayPath(t *testing.T) {
	id := "abcdefgh1234"
	if r := ParseRelayPath("/peer/"+id+"/api/sessions?x=1", "http"); r == nil || r.ID != id || r.Rest != "/api/sessions?x=1" {
		t.Fatalf("expected valid http relay route, got %+v", r)
	}
	if r := ParseRelayPath("/peer/"+id+"/api/agent/terminal/read", "http"); r != nil {
		t.Fatalf("agent API must never be relayed: %+v", r)
	}
	if r := ParseRelayPath("/peer/"+id+"/api/%61gent/terminal/read", "http"); r != nil {
		t.Fatalf("percent-encoded agent API must never be relayed: %+v", r)
	}
	if r := ParseRelayPath("/peer/"+id+"/api/sessions?url=https://example.com", "http"); r == nil {
		t.Fatalf("query string with // must not be rejected")
	}
	if r := ParseRelayPath("/peer/"+id+"/api/../secret", "http"); r != nil {
		t.Fatalf("dot segment must be refused: %+v", r)
	}
	if r := ParseRelayPath("/peer/"+id+"/ws?s=%241", "ws"); r == nil || r.Rest != "/ws?s=%241" {
		t.Fatalf("expected valid ws relay route, got %+v", r)
	}
}

func TestReachTargetsAndDecide(t *testing.T) {
	if !TargetsPort("http://127.0.0.1:8372", 8372) {
		t.Fatal("expected loopback target match")
	}
	if TargetsPort("http://10.0.0.1:8372", 8372) {
		t.Fatal("non-loopback should not match")
	}
	cfg := map[string]any{
		"Web": map[string]any{
			"mac.tail1.ts.net:8372": map[string]any{
				"Handlers": map[string]any{
					"/": map[string]any{"Proxy": "http://127.0.0.1:8372"},
				},
			},
		},
	}
	served, addr := ServedAt(cfg, 8372, "mac.tail1.ts.net")
	if !served || addr != "https://mac.tail1.ts.net:8372" {
		t.Fatalf("unexpected servedAt: %v %q", served, addr)
	}
	r := DecideReach(true, &TailscaleStatusData{BackendState: "Running", Self: &TailscaleNode{DNSName: "mac.tail1.ts.net."}}, cfg, 8372)
	if r.State != "serve" || r.Address != "https://mac.tail1.ts.net:8372" {
		t.Fatalf("unexpected reach: %+v", r)
	}
}

func writeFakeTailscale(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "tailscale")
	if err := os.WriteFile(p, []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestEnsureTailscaleServePreflightAndAutoServe(t *testing.T) {
	// Missing binary fails clearly.
	if _, _, err := EnsureTailscaleServe("", 8372, 2*time.Second); err == nil || !strings.Contains(err.Error(), "not found") {
		t.Fatalf("expected missing binary error, got %v", err)
	}

	// NeedsLogin fails with sign-in hint.
	needsLogin := writeFakeTailscale(t, `echo '{"BackendState":"NeedsLogin"}'`)
	if _, _, err := EnsureTailscaleServe(needsLogin, 8372, 2*time.Second); err == nil || !strings.Contains(err.Error(), "not signed in") {
		t.Fatalf("expected NeedsLogin error, got %v", err)
	}

	// Missing MagicDNS fails with DNS admin hint.
	noDNS := writeFakeTailscale(t, `echo '{"BackendState":"Running","Self":{"HostName":"box"}}'`)
	if _, _, err := EnsureTailscaleServe(noDNS, 8372, 2*time.Second); err == nil || !strings.Contains(err.Error(), "MagicDNS") {
		t.Fatalf("expected MagicDNS error, got %v", err)
	}

	// Auto-configures `tailscale serve --bg --https=8372 http://127.0.0.1:8372` when not yet served.
	stateFile := filepath.Join(t.TempDir(), "served")
	autoBin := writeFakeTailscale(t, `
if [ "$1" = "status" ]; then
  echo '{"BackendState":"Running","Self":{"HostName":"mac","DNSName":"mac.tail1.ts.net."}}'
  exit 0
fi
if [ "$1" = "serve" ] && [ "$2" = "status" ]; then
  if [ -f "`+stateFile+`" ]; then
    echo '{"Web":{"mac.tail1.ts.net:8372":{"Handlers":{"/":{"Proxy":"http://127.0.0.1:8372"}}}}}'
  else
    echo '{}'
  fi
  exit 0
fi
if [ "$1" = "serve" ] && [ "$2" = "--bg" ]; then
  echo "$*" > "`+stateFile+`"
  exit 0
fi
exit 1
`)
	origin, st, err := EnsureTailscaleServe(autoBin, 8372, 5*time.Second)
	if err != nil {
		t.Fatalf("EnsureTailscaleServe failed: %v", err)
	}
	if origin != "https://mac.tail1.ts.net:8372" || st == nil || st.BackendState != "Running" {
		t.Fatalf("unexpected origin=%q st=%+v", origin, st)
	}
	recorded, err := os.ReadFile(stateFile)
	if err != nil {
		t.Fatalf("expected tailscale serve --bg to be invoked: %v", err)
	}
	if !strings.Contains(string(recorded), "--https=8372 http://127.0.0.1:8372") {
		t.Fatalf("unexpected serve args: %q", string(recorded))
	}

	// Failing `tailscale serve` surfaces tailscale's error output.
	failServe := writeFakeTailscale(t, `
if [ "$1" = "status" ]; then
  echo '{"BackendState":"Running","Self":{"HostName":"mac","DNSName":"mac.tail1.ts.net."}}'
  exit 0
fi
if [ "$1" = "serve" ] && [ "$2" = "status" ]; then
  echo '{}'
  exit 0
fi
echo "Serve is not enabled on your tailnet" >&2
exit 1
`)
	if _, _, err := EnsureTailscaleServe(failServe, 8372, 5*time.Second); err == nil || !strings.Contains(err.Error(), "Serve is not enabled") {
		t.Fatalf("expected serve error propagation, got %v", err)
	}
}

func TestFindTailscaleWSLInterop(t *testing.T) {
	dir := t.TempDir()
	winExe := filepath.Join(dir, "tailscale.exe")
	if err := os.WriteFile(winExe, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if got := findTailscaleIn(dir, nil, nil); got != winExe {
		t.Fatalf("expected tailscale.exe fallback %q, got %q", winExe, got)
	}
	if got := findTailscaleIn("", nil, []string{winExe}); got != winExe {
		t.Fatalf("expected extraBins tailscale.exe %q, got %q", winExe, got)
	}
	// Native `tailscale` must take precedence over `tailscale.exe`.
	native := filepath.Join(dir, "tailscale")
	if err := os.WriteFile(native, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if got := findTailscaleIn(dir, nil, nil); got != native {
		t.Fatalf("expected native tailscale %q to beat tailscale.exe, got %q", native, got)
	}
	if !IsWindowsTailscale(winExe) || IsWindowsTailscale(native) {
		t.Fatalf("IsWindowsTailscale mismatch")
	}
	if got := DefaultListenPort(winExe, 8372); got != 8373 {
		t.Fatalf("DefaultListenPort(winExe, 8372) = %d, want 8373", got)
	}
	if got := DefaultListenPort(native, 8372); got != 8372 {
		t.Fatalf("DefaultListenPort(native, 8372) = %d, want 8372", got)
	}

	// EnsureTailscaleServeProxy publishes --https=8372 -> http://127.0.0.1:8373.
	stateFile := filepath.Join(t.TempDir(), "served-proxy")
	proxyBin := writeFakeTailscale(t, `
if [ "$1" = "status" ]; then
  echo '{"BackendState":"Running","Self":{"HostName":"win","DNSName":"win.tail1.ts.net."}}'
  exit 0
fi
if [ "$1" = "serve" ] && [ "$2" = "status" ]; then
  if [ -f "`+stateFile+`" ]; then
    echo '{"Web":{"win.tail1.ts.net:8372":{"Handlers":{"/":{"Proxy":"http://127.0.0.1:8373"}}}}}'
  else
    echo '{"Web":{"win.tail1.ts.net:8372":{"Handlers":{"/":{"Proxy":"http://127.0.0.1:8372"}}}}}'
  fi
  exit 0
fi
if [ "$1" = "serve" ] && [ "$2" = "--bg" ]; then
  echo "$*" > "`+stateFile+`"
  exit 0
fi
exit 1
`)
	origin, _, err := EnsureTailscaleServeProxy(proxyBin, 8372, 8373, 5*time.Second)
	if err != nil {
		t.Fatalf("EnsureTailscaleServeProxy failed: %v", err)
	}
	if origin != "https://win.tail1.ts.net:8372" {
		t.Fatalf("unexpected origin %q", origin)
	}
	recorded, err := os.ReadFile(stateFile)
	if err != nil || !strings.Contains(string(recorded), "--https=8372 http://127.0.0.1:8373") {
		t.Fatalf("expected serve proxy 8372->8373, got %q err=%v", string(recorded), err)
	}
}
