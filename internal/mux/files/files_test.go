package files

import (
	"os"
	"path/filepath"
	"testing"
)

func TestReadSaveConflictAndCRLF(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "sample.txt")
	if err := os.WriteFile(p, []byte("a\r\nb\r\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	svc := New(dir, nil)
	got, err := svc.Read(p, "")
	if err != nil {
		t.Fatal(err)
	}
	if got["eol"] != "crlf" || got["text"] != "a\nb\n" {
		t.Fatalf("unexpected read: %+v", got)
	}
	ver := got["version"].(string)
	if _, err := svc.Save(p, "stale-version", "x"); err == nil {
		t.Fatal("expected conflict on stale version")
	}
	if _, err := svc.Save(p, ver, "a\nc\n"); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(p)
	if string(raw) != "a\r\nc\r\n" {
		t.Fatalf("CRLF not preserved: %q", raw)
	}
}
