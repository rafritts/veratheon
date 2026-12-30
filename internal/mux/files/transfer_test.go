package files

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestUploadAndDownload(t *testing.T) {
	dir := t.TempDir()
	svc := New(dir, nil)

	// Upload new file.
	res, err := svc.Upload(dir, "report.txt", false, strings.NewReader("hello veratheon\n"))
	if err != nil {
		t.Fatalf("Upload new file failed: %v", err)
	}
	if res["name"] != "report.txt" {
		t.Fatalf("name = %v, want report.txt", res["name"])
	}

	// Reject collision without overwrite.
	if _, err := svc.Upload(dir, "report.txt", false, strings.NewReader("v2")); err == nil {
		t.Fatal("expected conflict error when overwrite=false")
	} else if he, ok := err.(*HTTPError); !ok || he.Status != http.StatusConflict {
		t.Fatalf("got err %v, want 409 Conflict", err)
	}

	// Allow overwrite when requested.
	if _, err := svc.Upload(dir, "report.txt", true, strings.NewReader("updated\n")); err != nil {
		t.Fatalf("Upload overwrite failed: %v", err)
	}

	// Reject path traversal names.
	for _, bad := range []string{"", ".", "..", "../evil.txt", "sub/file.txt", "a\\b.txt"} {
		if _, err := svc.Upload(dir, bad, true, strings.NewReader("x")); err == nil {
			t.Errorf("expected bad filename %q to fail", bad)
		}
	}

	// Download uploaded file.
	rec := httptest.NewRecorder()
	if err := svc.serveDownload(rec, filepath.Join(dir, "report.txt")); err != nil {
		t.Fatalf("serveDownload failed: %v", err)
	}
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if !strings.Contains(rec.Header().Get("Content-Disposition"), `attachment; filename="report.txt"`) {
		t.Fatalf("unexpected Content-Disposition: %q", rec.Header().Get("Content-Disposition"))
	}
	if !bytes.Equal(rec.Body.Bytes(), []byte("updated\n")) {
		t.Fatalf("body = %q, want updated\\n", rec.Body.String())
	}

	// Ensure no stray temp files remain.
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != "report.txt" {
		t.Fatalf("unexpected entries in dir: %v", entries)
	}
}
