package peers

import (
	"testing"
)

func TestOriginsAndHostOnly(t *testing.T) {
	if got := NormaliseOrigin("my-box.tail.ts.net", 4870); got != "https://my-box.tail.ts.net:4870" {
		t.Fatalf("got %q", got)
	}
	if got := NormaliseOrigin("https://My-Box.Tail.ts.net.:443/", 4870); got != "https://my-box.tail.ts.net" {
		t.Fatalf("got %q", got)
	}
	if got := NormaliseOrigin("https://box.ts.net/path", 4870); got != "" {
		t.Fatalf("expected empty for path, got %q", got)
	}
	if got := CanonicalOrigin("https://box.ts.net:4870"); got != "https://box.ts.net:4870" {
		t.Fatalf("got %q", got)
	}
	if got := CanonicalOrigin("https://BOX.ts.net:4870"); got != "" {
		t.Fatalf("expected empty for non-canonical uppercase, got %q", got)
	}
	if got := HostOnly("LocalHost:4870"); got != "localhost" {
		t.Fatalf("got %q", got)
	}
	if got := HostOnly("[::1]:4870"); got != "[::1]" {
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
	if r := ParseRelayPath("/peer/"+id+"/api/../secret", "http"); r != nil {
		t.Fatalf("dot segment must be refused: %+v", r)
	}
	if r := ParseRelayPath("/peer/"+id+"/ws?s=%241", "ws"); r == nil || r.Rest != "/ws?s=%241" {
		t.Fatalf("expected valid ws relay route, got %+v", r)
	}
}

func TestReachTargetsAndDecide(t *testing.T) {
	if !TargetsPort("http://127.0.0.1:4870", 4870) {
		t.Fatal("expected loopback target match")
	}
	if TargetsPort("http://10.0.0.1:4870", 4870) {
		t.Fatal("non-loopback should not match")
	}
	cfg := map[string]any{
		"Web": map[string]any{
			"mac.tail1.ts.net:4870": map[string]any{
				"Handlers": map[string]any{
					"/": map[string]any{"Proxy": "http://127.0.0.1:4870"},
				},
			},
		},
	}
	served, addr := ServedAt(cfg, 4870, "mac.tail1.ts.net")
	if !served || addr != "https://mac.tail1.ts.net:4870" {
		t.Fatalf("unexpected servedAt: %v %q", served, addr)
	}
	r := DecideReach(false, nil, true, &TailscaleStatusData{BackendState: "Running", Self: &TailscaleNode{DNSName: "mac.tail1.ts.net."}}, cfg, 4870)
	if r.State != "serve" || r.Address != "https://mac.tail1.ts.net:4870" {
		t.Fatalf("unexpected reach: %+v", r)
	}
}
