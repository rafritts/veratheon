package files

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"syscall"
	"time"
)

const (
	PasteImageCap = 20 << 20
	imageKeep     = 7 * 24 * time.Hour
	imageMaxCount = 200
)

var (
	pasteNameRe = regexp.MustCompile(`^paste-\d{8}-\d{6}-[0-9a-f]{12}\.(png|jpg|gif|webp)$`)
	heicBrandRe = regexp.MustCompile(`^(hei[cxms]|hev[cxms]|mif1|msf1|avi[fs])$`)
)

// SniffPasteImage classifies pasted image bytes as png, jpeg, gif, webp, heic, or "".
func SniffPasteImage(b []byte) (kind, ext, mime string) {
	if len(b) < 12 {
		return "", "", ""
	}
	if b[0] == 0x89 && string(b[1:8]) == "PNG\r\n\x1a\n" {
		return "png", "png", "image/png"
	}
	if b[0] == 0xff && b[1] == 0xd8 && b[2] == 0xff {
		return "jpeg", "jpg", "image/jpeg"
	}
	if string(b[:6]) == "GIF87a" || string(b[:6]) == "GIF89a" {
		return "gif", "gif", "image/gif"
	}
	if string(b[:4]) == "RIFF" && string(b[8:12]) == "WEBP" {
		return "webp", "webp", "image/webp"
	}
	if string(b[4:8]) == "ftyp" && heicBrandRe.MatchString(string(b[8:12])) {
		return "heic", "", ""
	}
	return "", "", ""
}

// Images stores pasted/attached images in a private 0700 temp directory.
type Images struct {
	dir string
}

// NewImages creates an image store in dir (or a private per-user temp dir).
func NewImages(dir string) *Images {
	if dir == "" {
		dir = filepath.Join(os.TempDir(), fmt.Sprintf("veratheon-images-%d", os.Getuid()))
	}
	return &Images{dir: dir}
}

func (im *Images) ensureDir() (string, error) {
	if err := os.MkdirAll(im.dir, 0o700); err != nil {
		return "", err
	}
	st, err := os.Lstat(im.dir)
	if err != nil || !st.IsDir() || st.Mode()&os.ModeSymlink != 0 {
		return "", httpErr(http.StatusInternalServerError, "The image directory is not safe to use", nil)
	}
	if raw, ok := st.Sys().(*syscall.Stat_t); ok && int(raw.Uid) != os.Getuid() {
		return "", httpErr(http.StatusInternalServerError, "The image directory is not owned by this user", nil)
	}
	if err := os.Chmod(im.dir, 0o700); err != nil {
		return "", httpErr(http.StatusInternalServerError, "Could not secure the image directory", nil)
	}
	return filepath.EvalSymlinks(im.dir)
}

// Prune removes old pasted images beyond imageKeep or imageMaxCount.
func (im *Images) Prune() {
	st, err := os.Lstat(im.dir)
	if err != nil || !st.IsDir() || st.Mode()&os.ModeSymlink != 0 {
		return
	}
	base, err := filepath.EvalSymlinks(im.dir)
	if err != nil {
		return
	}
	entries, err := os.ReadDir(base)
	if err != nil {
		return
	}
	type item struct {
		name string
		at   time.Time
	}
	var list []item
	for _, e := range entries {
		if !pasteNameRe.MatchString(e.Name()) {
			continue
		}
		if info, err := e.Info(); err == nil && info.Mode().IsRegular() {
			list = append(list, item{name: e.Name(), at: info.ModTime()})
		}
	}
	sort.Slice(list, func(i, j int) bool { return list[i].at.After(list[j].at) })
	cutoff := time.Now().Add(-imageKeep)
	for i, it := range list {
		if i >= imageMaxCount || it.at.Before(cutoff) {
			_ = os.Remove(filepath.Join(base, it.name))
		}
	}
}

// Handle serves POST /api/sessions/<id>/images.
func (im *Images) Handle(w http.ResponseWriter, r *http.Request) error {
	if r.Method != http.MethodPost {
		return httpErr(http.StatusMethodNotAllowed, "Method not allowed", nil)
	}
	buf, err := io.ReadAll(io.LimitReader(r.Body, PasteImageCap+1))
	if err != nil {
		return httpErr(http.StatusBadRequest, "Could not read image", nil)
	}
	if len(buf) > PasteImageCap {
		return httpErr(http.StatusRequestEntityTooLarge, "Images can be up to 20 MB", nil)
	}
	if len(buf) == 0 {
		return httpErr(http.StatusBadRequest, "No image in the request", nil)
	}
	kind, ext, mime := SniffPasteImage(buf)
	if kind == "heic" {
		return httpErr(http.StatusUnsupportedMediaType, "HEIC images can’t be read by coding agents. Send it as JPEG or PNG.", nil)
	}
	if kind == "" {
		return httpErr(http.StatusUnsupportedMediaType, "Only PNG, JPEG, GIF and WebP images can be attached.", nil)
	}
	base, err := im.ensureDir()
	if err != nil {
		return err
	}
	rb := make([]byte, 6)
	_, _ = rand.Read(rb)
	name := fmt.Sprintf("paste-%s-%s.%s", time.Now().Format("20060102-150405"), hex.EncodeToString(rb), ext)
	dst := filepath.Join(base, name)
	f, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.Write(buf); err != nil {
		_ = f.Close()
		_ = os.Remove(dst)
		return err
	}
	_ = f.Close()
	go im.Prune()

	b, _ := json.Marshal(map[string]any{"path": dst, "type": mime, "size": len(buf)})
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusCreated)
	_, _ = w.Write(b)
	return nil
}
