package hostcfg

import (
	"testing"
)

func TestLoadHostAndMutations(t *testing.T) {
	dir := t.TempDir()
	h := LoadHost(dir)
	if !ValidHostID(h.ID()) {
		t.Fatalf("invalid generated host ID: %q", h.ID())
	}
	if !h.SetName("mac-mini") || h.Name() != "mac-mini" {
		t.Fatalf("SetName failed")
	}
	if !h.SetColor("blue") || h.Color() != "blue" {
		t.Fatalf("SetColor failed")
	}
	if h.SetColor("chartreuse") {
		t.Fatalf("invalid color should fail")
	}
	h2 := LoadHost(dir)
	if h2.ID() != h.ID() || h2.Name() != "mac-mini" || h2.Color() != "blue" {
		t.Fatalf("host persistence mismatch: %+v", h2.Info("dev", 0))
	}
}
