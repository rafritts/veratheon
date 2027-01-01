// Package files serves safe directory listing, file viewing/editing (with
// optimistic version locking and BOM/CRLF preservation), hardened git status
// & diff, and pasted image uploads for a tmux session.
package files

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"syscall"
	"unicode/utf8"

	"github.com/rafritts/veratheon/internal/mux/hostcfg"
	"github.com/rafritts/veratheon/internal/mux/tmux"
)

const (
	TextCap    = 2 << 20
	ImageCap   = 10 << 20
	listCap    = 3000
	changesCap = 1000
	diffCap    = 1 << 20
	checkCap   = 100
	bodyCap    = 8 << 20
)

var heavyDirs = map[string]bool{".git": true, "node_modules": true}

// HTTPError carries an HTTP status code and optional JSON fields for API callers.
type HTTPError struct {
	Status int
	Msg    string
	Extra  map[string]any
}

func (e *HTTPError) Error() string { return e.Msg }

func httpErr(status int, msg string, extra map[string]any) *HTTPError {
	return &HTTPError{Status: status, Msg: msg, Extra: extra}
}

// Service handles file and git operations scoped to tmux session directories.
type Service struct {
	home      string
	tm        *tmux.Client
	saveMu    sync.Mutex
	pathLocks map[string]*pathLockEntry
}

type pathLockEntry struct {
	mu   sync.Mutex
	refs int
}

// New creates a file service rooted at home for display shortening.
func New(home string, tm *tmux.Client) *Service {
	return &Service{home: home, tm: tm, pathLocks: map[string]*pathLockEntry{}}
}

func (s *Service) lockPath(real string) func() {
	s.saveMu.Lock()
	if s.pathLocks == nil {
		s.pathLocks = map[string]*pathLockEntry{}
	}
	e := s.pathLocks[real]
	if e == nil {
		e = &pathLockEntry{}
		s.pathLocks[real] = e
	}
	e.refs++
	s.saveMu.Unlock()
	e.mu.Lock()
	return func() {
		e.mu.Unlock()
		s.saveMu.Lock()
		e.refs--
		if e.refs == 0 && s.pathLocks[real] == e {
			delete(s.pathLocks, real)
		}
		s.saveMu.Unlock()
	}
}

// Display turns paths under home into ~/... for UI display.
func (s *Service) Display(p string) string {
	return hostcfg.TildePath(p, s.home)
}

// SessionCwd returns the active pane's current directory for session id.
func (s *Service) SessionCwd(ctx context.Context, id string) string {
	rows, err := s.tm.RunFields(ctx, []string{"display-message", "-p", "-t", id}, []string{"pane_current_path"})
	if err == nil && len(rows) > 0 && len(rows[0]) > 0 && filepath.IsAbs(rows[0][0]) {
		return rows[0][0]
	}
	return s.home
}

// Resolve resolves p relative to cwd (supporting ~ and absolute paths).
func (s *Service) Resolve(cwd, p string) (string, error) {
	if p == "" {
		return cwd, nil
	}
	if len(p) > 4096 || strings.ContainsRune(p, 0) {
		return "", httpErr(http.StatusBadRequest, "Bad path", nil)
	}
	if p == "~" {
		return s.home, nil
	}
	if strings.HasPrefix(p, "~/") {
		return filepath.Join(s.home, p[2:]), nil
	}
	if filepath.IsAbs(p) {
		return filepath.Clean(p), nil
	}
	return filepath.Clean(filepath.Join(cwd, p)), nil
}

func imageMIME(buf []byte) string {
	switch {
	case len(buf) >= 8 && bytes.Equal(buf[:8], []byte{0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a}):
		return "image/png"
	case len(buf) >= 3 && buf[0] == 0xff && buf[1] == 0xd8 && buf[2] == 0xff:
		return "image/jpeg"
	case len(buf) >= 4 && string(buf[:4]) == "GIF8":
		return "image/gif"
	case len(buf) >= 12 && string(buf[:4]) == "RIFF" && string(buf[8:12]) == "WEBP":
		return "image/webp"
	case len(buf) >= 2 && buf[0] == 0x42 && buf[1] == 0x4d:
		return "image/bmp"
	case len(buf) >= 4 && buf[0] == 0x00 && buf[1] == 0x00 && buf[2] == 0x01 && buf[3] == 0x00:
		return "image/x-icon"
	default:
		return ""
	}
}

func hashHex(buf []byte) string {
	sum := sha256.Sum256(buf)
	return hex.EncodeToString(sum[:16])
}

func statVersion(st os.FileInfo) string {
	var ino uint64
	if sys, ok := st.Sys().(*syscall.Stat_t); ok {
		ino = sys.Ino
	}
	return fmt.Sprintf("s%x-%x-%x", st.Size(), ino, st.ModTime().UnixMicro())
}

func fsErr(err error, what string) error {
	var he *HTTPError
	if errors.As(err, &he) {
		return he
	}
	switch {
	case errors.Is(err, os.ErrNotExist), errors.Is(err, syscall.ENOTDIR):
		return httpErr(http.StatusNotFound, "No such "+what, nil)
	case errors.Is(err, os.ErrPermission):
		return httpErr(http.StatusForbidden, "Access denied", nil)
	case errors.Is(err, syscall.ELOOP):
		return httpErr(http.StatusBadRequest, "Too many levels of symbolic links", nil)
	case errors.Is(err, syscall.ENAMETOOLONG):
		return httpErr(http.StatusBadRequest, "Path too long", nil)
	case errors.Is(err, syscall.EISDIR):
		return httpErr(http.StatusBadRequest, "That is a directory", nil)
	default:
		return httpErr(http.StatusInternalServerError, "Could not access the "+what, nil)
	}
}

func openRegular(abs string) (*os.File, os.FileInfo, error) {
	st, err := os.Stat(abs)
	if err != nil {
		return nil, nil, fsErr(err, "file")
	}
	if st.IsDir() {
		return nil, nil, httpErr(http.StatusBadRequest, "That is a directory", map[string]any{"type": "dir"})
	}
	if !st.Mode().IsRegular() {
		return nil, nil, httpErr(http.StatusBadRequest, "Not a regular file", nil)
	}
	f, err := os.OpenFile(abs, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, nil, fsErr(err, "file")
	}
	st2, err := f.Stat()
	if err != nil || !st2.Mode().IsRegular() {
		_ = f.Close()
		return nil, nil, httpErr(http.StatusBadRequest, "Not a regular file", nil)
	}
	return f, st2, nil
}

func decodeText(buf []byte) (string, bool) {
	if bytes.IndexByte(buf, 0) >= 0 {
		return "", false
	}
	if !utf8.Valid(buf) {
		return "", false
	}
	return string(buf), true
}

type textMeta struct {
	text         string
	eol          string
	bom          bool
	finalNewline bool
}

func splitText(raw string) textMeta {
	bom := strings.HasPrefix(raw, "\ufeff")
	t := strings.TrimPrefix(raw, "\ufeff")
	crlf := strings.Count(t, "\r\n")
	lf := strings.Count(t, "\n") - crlf
	eol := "lf"
	if crlf > lf {
		eol = "crlf"
		t = strings.ReplaceAll(t, "\r\n", "\n")
	}
	return textMeta{text: t, eol: eol, bom: bom, finalNewline: strings.HasSuffix(t, "\n")}
}

func joinText(text, eol string, bom, finalNewline bool) []byte {
	t := strings.ReplaceAll(text, "\r\n", "\n")
	if finalNewline && t != "" && !strings.HasSuffix(t, "\n") {
		t += "\n"
	}
	if eol == "crlf" {
		t = strings.ReplaceAll(t, "\n", "\r\n")
	}
	if bom {
		t = "\ufeff" + t
	}
	return []byte(t)
}

func isWritable(abs string) bool {
	return syscall.Access(abs, 0x2) == nil
}

// Read returns metadata and UTF-8 content (or image/binary/large classification).
func (s *Service) Read(abs, known string) (map[string]any, error) {
	f, st, err := openRegular(abs)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()

	base := map[string]any{
		"path":    abs,
		"display": s.Display(abs),
		"name":    filepath.Base(abs),
		"size":    st.Size(),
		"mode":    uint32(st.Mode().Perm()),
		"mtime":   st.ModTime().UnixMilli(),
	}
	head := make([]byte, int(min(st.Size(), 16)))
	if len(head) > 0 {
		_, _ = f.ReadAt(head, 0)
	}
	if mime := imageMIME(head); mime != "" {
		ver := statVersion(st)
		if known != "" && known == ver {
			return map[string]any{"unchanged": true, "version": ver}, nil
		}
		kind := "image"
		if st.Size() > ImageCap {
			kind = "large"
		}
		base["kind"], base["mime"], base["version"], base["cap"] = kind, mime, ver, ImageCap
		return base, nil
	}
	if st.Size() > TextCap {
		ver := statVersion(st)
		if known != "" && known == ver {
			return map[string]any{"unchanged": true, "version": ver}, nil
		}
		base["kind"], base["version"], base["cap"] = "large", ver, TextCap
		return base, nil
	}
	buf, err := io.ReadAll(io.LimitReader(f, TextCap+1))
	if err != nil {
		return nil, fsErr(err, "file")
	}
	if int64(len(buf)) > TextCap {
		ver := statVersion(st)
		if known != "" && known == ver {
			return map[string]any{"unchanged": true, "version": ver}, nil
		}
		base["kind"], base["version"], base["cap"] = "large", ver, TextCap
		return base, nil
	}
	ver := hashHex(buf)
	if known != "" && known == ver {
		return map[string]any{"unchanged": true, "version": ver}, nil
	}
	raw, ok := decodeText(buf)
	if !ok {
		base["kind"], base["version"] = "binary", ver
		return base, nil
	}
	tm := splitText(raw)
	base["kind"] = "text"
	base["version"] = ver
	base["text"] = tm.text
	base["eol"] = tm.eol
	base["bom"] = tm.bom
	base["finalNewline"] = tm.finalNewline
	base["writable"] = isWritable(abs)
	return base, nil
}

// List returns directory entries sorted dirs-first, case-insensitively.
func (s *Service) List(abs string) (map[string]any, error) {
	st, err := os.Stat(abs)
	if err != nil {
		return nil, fsErr(err, "directory")
	}
	if !st.IsDir() {
		return nil, httpErr(http.StatusBadRequest, "Not a directory", nil)
	}
	dirents, err := os.ReadDir(abs)
	if err != nil {
		return nil, fsErr(err, "directory")
	}
	truncated := len(dirents) > listCap
	if truncated {
		dirents = dirents[:listCap]
	}
	entries := make([]map[string]any, 0, len(dirents))
	for _, d := range dirents {
		e := map[string]any{"name": d.Name(), "type": "other"}
		full := filepath.Join(abs, d.Name())
		var info os.FileInfo
		if d.Type()&os.ModeSymlink != 0 {
			e["link"] = true
			info, err = os.Stat(full)
			if err != nil {
				e["type"] = "broken"
				entries = append(entries, e)
				continue
			}
		} else {
			info, err = d.Info()
			if err != nil {
				entries = append(entries, e)
				continue
			}
		}
		switch {
		case info.IsDir():
			e["type"] = "dir"
			if heavyDirs[d.Name()] {
				e["heavy"] = true
			}
		case info.Mode().IsRegular():
			e["type"] = "file"
			e["size"] = info.Size()
		}
		entries = append(entries, e)
	}
	sort.Slice(entries, func(i, j int) bool {
		di := entries[i]["type"] == "dir"
		dj := entries[j]["type"] == "dir"
		if di != dj {
			return di
		}
		return strings.ToLower(entries[i]["name"].(string)) < strings.ToLower(entries[j]["name"].(string))
	})
	parent := filepath.Dir(abs)
	var parentVal any = parent
	if parent == abs {
		parentVal = nil
	}
	return map[string]any{"path": abs, "display": s.Display(abs), "parent": parentVal, "entries": entries, "truncated": truncated}, nil
}

// Save atomically writes text to abs when version matches the on-disk hash.
func (s *Service) Save(abs, version, text string) (map[string]any, error) {
	if version == "" {
		return nil, httpErr(http.StatusBadRequest, "Missing version", nil)
	}
	if len(text) > TextCap {
		return nil, httpErr(http.StatusRequestEntityTooLarge, "Too large to save here", nil)
	}
	real, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return nil, fsErr(err, "file")
	}
	unlock := s.lockPath(real)
	defer unlock()
	cur, err := s.Read(real, "")
	if err != nil {
		return nil, err
	}
	if cur["kind"] != "text" {
		return nil, httpErr(http.StatusBadRequest, "Only text files can be saved here", nil)
	}
	if cur["version"] != version {
		cur["path"], cur["display"], cur["name"] = abs, s.Display(abs), filepath.Base(abs)
		return nil, httpErr(http.StatusConflict, "The file changed on disk", map[string]any{"conflict": true, "current": cur})
	}
	if !isWritable(real) {
		return nil, httpErr(http.StatusForbidden, "The file is read-only", nil)
	}
	data := joinText(text, cur["eol"].(string), cur["bom"].(bool), cur["finalNewline"].(bool))
	if len(data) > TextCap {
		return nil, httpErr(http.StatusRequestEntityTooLarge, "Too large to save here", nil)
	}
	mode := os.FileMode(cur["mode"].(uint32))
	rb := make([]byte, 8)
	_, _ = rand.Read(rb)
	tmp := filepath.Join(filepath.Dir(real), fmt.Sprintf(".veratheon-save-%s.tmp", hex.EncodeToString(rb)))
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
	if err != nil {
		return nil, fsErr(err, "file")
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		_ = os.Remove(tmp)
		return nil, fsErr(err, "file")
	}
	_ = f.Chmod(mode)
	_ = f.Sync()
	if err := f.Close(); err != nil {
		_ = os.Remove(tmp)
		return nil, fsErr(err, "file")
	}
	if err := os.Rename(tmp, real); err != nil {
		_ = os.Remove(tmp)
		return nil, fsErr(err, "file")
	}
	return map[string]any{"version": hashHex(data), "size": len(data)}, nil
}
