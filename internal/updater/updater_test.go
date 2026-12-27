package updater

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCompareVersions(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"v0.1.4", "v0.1.5", -1},
		{"v0.1.4+23f1547", "v0.1.4", 0},
		{"v0.1.10", "v0.1.9", 1},
		{"v0.1.5-rc1", "v0.1.5", -1},
		{"dev", "v0.1.0", -1},
		{"v0.2.0", "v0.1.99", 1},
	}
	for _, tc := range cases {
		if got := CompareVersions(tc.a, tc.b); got != tc.want {
			t.Errorf("CompareVersions(%q, %q) = %d, want %d", tc.a, tc.b, got, tc.want)
		}
	}
}

func makeTestTarball(t *testing.T, files map[string]string) ([]byte, string) {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for name, body := range files {
		if err := tw.WriteHeader(&tar.Header{
			Name:     name,
			Mode:     0o755,
			Size:     int64(len(body)),
			Typeflag: tar.TypeReg,
		}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	data := buf.Bytes()
	sum := sha256.Sum256(data)
	return data, hex.EncodeToString(sum[:])
}

func TestCheckAndInstallVerified(t *testing.T) {
	asset, err := AssetName("linux", "amd64")
	if err != nil {
		t.Fatal(err)
	}
	tarBytes, sum := makeTestTarball(t, map[string]string{
		"veratheon":      "#!/bin/sh\necho 'veratheon v0.1.9+abc1234'\n",
		"veratheon-tray": "#!/bin/sh\necho tray\n",
		"README.md":      "ignored",
	})
	checksums := fmt.Sprintf("%s  %s\n", sum, asset)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/releases/latest":
			w.Header().Set("Location", "/releases/tag/v0.1.9")
			w.WriteHeader(http.StatusFound)
		case "/releases/download/v0.1.9/checksums.txt":
			_, _ = w.Write([]byte(checksums))
		case "/releases/download/v0.1.9/" + asset:
			_, _ = w.Write(tarBytes)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	dir := t.TempDir()
	targetBin := filepath.Join(dir, "veratheon")
	if err := os.WriteFile(targetBin, []byte("old"), 0o755); err != nil {
		t.Fatal(err)
	}

	chk, err := Check(context.Background(), CheckOptions{
		CurrentVersion:  "v0.1.4+23f1547",
		TargetBin:       targetBin,
		GOOS:            "linux",
		GOARCH:          "amd64",
		HTTPClient:      srv.Client(),
		ReleasesBaseURL: srv.URL + "/releases",
		APIBaseURL:      srv.URL,
	})
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	if !chk.UpdateAvailable || chk.Latest != "v0.1.9" || !chk.CanUpdate {
		t.Fatalf("unexpected check result: %+v", chk)
	}

	res, err := Install(context.Background(), InstallOptions{
		CurrentVersion:  "v0.1.4+23f1547",
		TargetBin:       targetBin,
		GOOS:            "linux",
		GOARCH:          "amd64",
		HTTPClient:      srv.Client(),
		ReleasesBaseURL: srv.URL + "/releases",
		APIBaseURL:      srv.URL,
	})
	if err != nil {
		t.Fatalf("Install: %v", err)
	}
	if !res.Installed || res.ToVersion != "v0.1.9" || !strings.Contains(res.VerifiedVersion, "v0.1.9") {
		t.Fatalf("unexpected install result: %+v", res)
	}
	if _, err := os.Stat(filepath.Join(dir, "veratheon-tray")); err != nil {
		t.Fatalf("expected veratheon-tray installed: %v", err)
	}
}

func TestInstallRejectsChecksumMismatch(t *testing.T) {
	asset, _ := AssetName("darwin", "arm64")
	tarBytes, _ := makeTestTarball(t, map[string]string{
		"veratheon": "fake",
	})
	badChecksums := fmt.Sprintf("%s  %s\n", strings.Repeat("0", 64), asset)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/releases/download/v0.1.9/checksums.txt":
			_, _ = w.Write([]byte(badChecksums))
		case "/releases/download/v0.1.9/" + asset:
			_, _ = w.Write(tarBytes)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	dir := t.TempDir()
	targetBin := filepath.Join(dir, "veratheon")
	if err := os.WriteFile(targetBin, []byte("original"), 0o755); err != nil {
		t.Fatal(err)
	}
	_, err := Install(context.Background(), InstallOptions{
		CurrentVersion:  "v0.1.4",
		TargetVersion:   "v0.1.9",
		TargetBin:       targetBin,
		GOOS:            "darwin",
		GOARCH:          "arm64",
		HTTPClient:      srv.Client(),
		ReleasesBaseURL: srv.URL + "/releases",
		SkipExecCheck:   true,
	})
	if err == nil || !strings.Contains(err.Error(), "SHA-256 mismatch") {
		t.Fatalf("expected SHA-256 mismatch error, got %v", err)
	}
	got, _ := os.ReadFile(targetBin)
	if string(got) != "original" {
		t.Fatalf("target binary was modified on checksum failure: %q", string(got))
	}
}
