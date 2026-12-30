package files

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

const (
	DownloadCap = 100 << 20
	UploadCap   = 50 << 20
)

func safeFilename(raw string) (string, bool) {
	name := strings.TrimSpace(raw)
	if name == "" || len(name) > 255 || name == "." || name == ".." {
		return "", false
	}
	if strings.ContainsAny(name, "/\\\x00") || filepath.Base(name) != name {
		return "", false
	}
	return name, true
}

func asciiFallbackName(name string) string {
	var b strings.Builder
	for _, r := range name {
		if r >= 0x20 && r <= 0x7e && r != '"' && r != '\\' && r != ';' {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	out := strings.TrimSpace(b.String())
	if out == "" {
		return "download"
	}
	return out
}

func (s *Service) serveDownload(w http.ResponseWriter, abs string) error {
	f, st, err := openRegular(abs)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	if st.Size() > DownloadCap {
		return httpErr(http.StatusRequestEntityTooLarge, "File is too large to download here (100 MB cap)", nil)
	}
	name := filepath.Base(abs)
	fallback := asciiFallbackName(name)
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Length", strconv.FormatInt(st.Size(), 10))
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"; filename*=UTF-8''%s`, fallback, url.PathEscape(name)))
	w.WriteHeader(http.StatusOK)
	_, _ = io.Copy(w, io.LimitReader(f, DownloadCap))
	return nil
}

// Upload writes a raw request body atomically to dir/name.
func (s *Service) Upload(dir, rawName string, overwrite bool, body io.Reader) (map[string]any, error) {
	name, ok := safeFilename(rawName)
	if !ok {
		return nil, httpErr(http.StatusBadRequest, "Invalid file name", nil)
	}
	st, err := os.Stat(dir)
	if err != nil {
		return nil, fsErr(err, "directory")
	}
	if !st.IsDir() {
		return nil, httpErr(http.StatusBadRequest, "Target is not a directory", nil)
	}
	realDir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return nil, fsErr(err, "directory")
	}
	dst := filepath.Join(realDir, name)
	mode := os.FileMode(0o644)
	if info, err := os.Lstat(dst); err == nil {
		if info.IsDir() {
			return nil, httpErr(http.StatusBadRequest, "A folder with that name already exists", nil)
		}
		if !overwrite {
			return nil, httpErr(http.StatusConflict, "A file with that name already exists", map[string]any{"exists": true})
		}
		if p := info.Mode().Perm(); p != 0 {
			mode = p
		}
	} else if !os.IsNotExist(err) {
		return nil, fsErr(err, "file")
	}

	rb := make([]byte, 8)
	_, _ = rand.Read(rb)
	tmp := filepath.Join(realDir, fmt.Sprintf(".veratheon-upload-%s.tmp", hex.EncodeToString(rb)))
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
	if err != nil {
		return nil, fsErr(err, "file")
	}
	n, err := io.Copy(f, io.LimitReader(body, UploadCap+1))
	if err != nil {
		_ = f.Close()
		_ = os.Remove(tmp)
		return nil, fsErr(err, "file")
	}
	if n > UploadCap {
		_ = f.Close()
		_ = os.Remove(tmp)
		return nil, httpErr(http.StatusRequestEntityTooLarge, "File is too large to upload here (50 MB cap)", nil)
	}
	_ = f.Chmod(mode)
	_ = f.Sync()
	if err := f.Close(); err != nil {
		_ = os.Remove(tmp)
		return nil, fsErr(err, "file")
	}
	if overwrite {
		if err := os.Rename(tmp, dst); err != nil {
			_ = os.Remove(tmp)
			return nil, fsErr(err, "file")
		}
	} else {
		// Atomic non-overwrite: os.Link fails with EEXIST if dst appeared during upload.
		if err := os.Link(tmp, dst); err != nil {
			_ = os.Remove(tmp)
			if os.IsExist(err) {
				return nil, httpErr(http.StatusConflict, "A file with that name already exists", map[string]any{"exists": true})
			}
			return nil, fsErr(err, "file")
		}
		_ = os.Remove(tmp)
	}
	return map[string]any{
		"path":    dst,
		"display": s.Display(dst),
		"name":    name,
		"size":    n,
	}, nil
}
