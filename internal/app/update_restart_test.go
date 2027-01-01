package app

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/rafritts/veratheon/internal/mux/peers"
	"github.com/rafritts/veratheon/internal/updater"
)

func TestListenAndServeReturnsRestartRequestedError(t *testing.T) {
	srv, err := New(Config{
		ConfigDir:          t.TempDir(),
		Port:               0,
		HasFixed:           true,
		SkipTailscaleCheck: true,
		Build:              BuildInfo{ID: "v0.1.7", Version: "v0.1.7"},
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	ready := make(chan struct{})
	srv.SetOnListening(func(int) { close(ready) })

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- srv.ListenAndServe(ctx)
	}()

	select {
	case <-ready:
	case <-time.After(3 * time.Second):
		t.Fatal("server did not start listening")
	}

	srv.requestRestart(RestartRequestedError{TargetBin: "/tmp/fake-veratheon"})

	select {
	case err := <-done:
		var req *RestartRequestedError
		if !errors.As(err, &req) {
			t.Fatalf("expected RestartRequestedError, got %v", err)
		}
		if req.TargetBin != "/tmp/fake-veratheon" {
			t.Fatalf("unexpected target bin: %q", req.TargetBin)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("ListenAndServe did not return after restart request")
	}
}

func TestHostUpdatePeerReportsCannotUpdate(t *testing.T) {
	srv, err := New(Config{
		ConfigDir:          t.TempDir(),
		Port:               0,
		HasFixed:           true,
		SkipTailscaleCheck: true,
		Build:              BuildInfo{ID: "v0.1.7", Version: "v0.1.7"},
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	srv.upd.checkFn = func(context.Context, updater.CheckOptions) (*updater.CheckResult, error) {
		return &updater.CheckResult{
			Current:         "v0.1.7",
			Latest:          "v0.1.8",
			UpdateAvailable: true,
			CanUpdate:       true,
		}, nil
	}

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/host/update", nil)
	srv.handleHostUpdate(rec, req, "peer")
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}
	var payload map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if payload["canUpdate"] != false {
		t.Fatalf("expected canUpdate=false for peer access, got %v", payload["canUpdate"])
	}
	if payload["reason"] == "" {
		t.Fatal("expected non-empty reason for peer access")
	}
}

func TestTaggedTailscaleCallerReturnsForbidden(t *testing.T) {
	srv, err := New(Config{
		ConfigDir:          t.TempDir(),
		Port:               0,
		HasFixed:           true,
		SkipTailscaleCheck: true,
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	srv.observeTailscale(&peers.TailscaleStatusData{
		BackendState: "Running",
		Self: &peers.TailscaleNode{
			UserID:       42,
			HostName:     "dev-vm",
			DNSName:      "dev-vm.tail.ts.net.",
			TailscaleIPs: []string{"100.64.0.10"},
			Tags:         []string{"tag:server"},
		},
	})
	req := httptest.NewRequest(http.MethodGet, "https://dev-vm.tail.ts.net:8372/api/sessions", nil)
	req.Host = "dev-vm.tail.ts.net:8372"
	req.Header.Set("X-Forwarded-For", "100.64.0.20")
	req.Header.Set("Tailscale-User-Login", "alice@example.com")
	code, msg := srv.checkTailscaleCaller(req)
	if code != http.StatusForbidden {
		t.Fatalf("expected 403 for tagged node, got %d (%s)", code, msg)
	}
}
