package main

import (
	"bytes"
	"image/png"
	"os"
	"path/filepath"
	"testing"
)

func TestEmbeddedIcons(t *testing.T) {
	for _, look := range looks {
		tpl, reg := iconBytes("darwin", look)
		if len(tpl) == 0 {
			t.Fatalf("missing darwin template icon for %q", look)
		}
		if len(reg) == 0 {
			t.Fatalf("missing color icon for %q", look)
		}
		img, err := png.Decode(bytes.NewReader(tpl))
		if err != nil {
			t.Fatalf("decode mono-%s.png: %v", look, err)
		}
		if img.Bounds().Dx() != 32 || img.Bounds().Dy() != 32 {
			t.Fatalf("mono-%s.png size = %dx%d, want 32x32", look, img.Bounds().Dx(), img.Bounds().Dy())
		}
		ltpl, lreg := iconBytes("linux", look)
		if ltpl != nil || len(lreg) == 0 {
			t.Fatalf("linux icons for %q: tpl=%v reg=%d", look, ltpl != nil, len(lreg))
		}
	}
}

func TestServicePort(t *testing.T) {
	tmp := t.TempDir()
	noEnv := func(string) string { return "" }
	if got := servicePort(noEnv, tmp); got != 8372 {
		t.Fatalf("default port = %d, want 8372", got)
	}
	if err := os.WriteFile(filepath.Join(tmp, "agent.json"), []byte(`{"port":9100,"token":"x"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := servicePort(noEnv, tmp); got != 9100 {
		t.Fatalf("agent.json port = %d, want 9100", got)
	}
	env9200 := func(k string) string {
		if k == "VERATHEON_PORT" {
			return "9200"
		}
		return ""
	}
	if got := servicePort(env9200, tmp); got != 9200 {
		t.Fatalf("VERATHEON_PORT = %d, want 9200", got)
	}
}

func TestBuildModelIconsAndCopy(t *testing.T) {
	stopped := BuildModel(Inputs{Base: "http://127.0.0.1:8372", HaveCommand: true, Mac: true})
	if stopped.Icon != "stopped" {
		t.Fatalf("stopped icon = %q", stopped.Icon)
	}
	if stopped.Groups[0][0].Label != "Veratheon is not running" {
		t.Fatalf("stopped label = %q", stopped.Groups[0][0].Label)
	}

	running := BuildModel(Inputs{
		Base:        "http://127.0.0.1:8372",
		HaveCommand: true,
		Mac:         true,
		Snap: Snapshot{
			Answered: true,
			Sessions: []Session{
				{ID: "$1", Name: "dev", Path: "/Users/me/proj", Waiting: true, Attention: "bell"},
				{ID: "$2", Name: "logs", Path: "/Users/me/proj"},
			},
			Reach: &Reach{Known: true, Reachable: true, Address: "https://mac.ts.net:8372"},
		},
	})
	if running.Icon != "waiting" {
		t.Fatalf("waiting icon = %q", running.Icon)
	}
	if running.Title != "1" {
		t.Fatalf("mac waiting title = %q, want 1", running.Title)
	}
	if got := running.Groups[0][1].Arg; got != "http://127.0.0.1:8372/?s=%241" {
		t.Fatalf("session deep-link = %q, want http://127.0.0.1:8372/?s=%%241", got)
	}
}

func TestRunVeratheonExecError(t *testing.T) {
	_, code, err := runVeratheon([]string{"/nonexistent-veratheon-binary-xyz"}, "start")
	if err == nil || code != -1 {
		t.Fatalf("expected non-nil exec error and code -1, got code=%d err=%v", code, err)
	}
}
