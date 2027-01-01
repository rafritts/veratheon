package files

import (
	"bytes"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDecodeTextScansFullBufferForNUL(t *testing.T) {
	buf := bytes.Repeat([]byte("a"), 16384)
	buf[12000] = 0
	if _, ok := decodeText(buf); ok {
		t.Fatal("expected NUL byte after 8 KiB to classify as binary")
	}
}

func TestSaveChecksCapAfterCRLFExpansion(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "crlf.txt")
	if err := os.WriteFile(p, []byte("a\r\nb\r\n"), 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	svc := New(dir, nil)
	cur, err := svc.Read(p, "")
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	// Each "\n" expands to "\r\n", pushing total bytes over TextCap even though len(text) < TextCap.
	big := strings.Repeat("a\n", (TextCap/2)+10)
	if len(big) > TextCap {
		big = strings.Repeat("\n", (TextCap/2)+10)
	}
	_, err = svc.Save(p, cur["version"].(string), big)
	he, ok := err.(*HTTPError)
	if !ok || he.Status != http.StatusRequestEntityTooLarge {
		t.Fatalf("expected 413 after CRLF expansion, got %v", err)
	}
}
