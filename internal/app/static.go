package app

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/mux/hostcfg"
)

const (
	ownFontMaxBytes = 32 << 20
	ownFontCSP      = "default-src 'none'; style-src 'unsafe-inline'; sandbox"
)

var (
	hljsRe      = regexp.MustCompile(`^/vendor/hljs/(?:(core)|lang/([a-z0-9-]{1,40}))\.js$`)
	vendorPkgRe = regexp.MustCompile(`^/vendor/([^/]+)/((?:lib|css)/[^/]+)$`)
	agentMarkRe = regexp.MustCompile(`^/icons/agents/([a-z0-9-]{1,40}\.(?:svg|png))$`)
	ownFontRe   = regexp.MustCompile(`^/fonts-own/([a-z0-9-]{1,40})/([^/]{1,400})$`)
	buildSafeRe = regexp.MustCompile(`[^\w.:+-]`)
)

var staticMIME = map[string]string{
	".html":        "text/html; charset=utf-8",
	".js":          "text/javascript; charset=utf-8",
	".mjs":         "text/javascript; charset=utf-8",
	".css":         "text/css; charset=utf-8",
	".json":        "application/json; charset=utf-8",
	".webmanifest": "application/manifest+json; charset=utf-8",
	".svg":         "image/svg+xml",
	".png":         "image/png",
	".map":         "application/json; charset=utf-8",
	".ico":         "image/x-icon",
	".woff2":       "font/woff2",
	".ttf":         "font/ttf",
	".otf":         "font/otf",
}

var ownFontTypes = map[string]string{
	".woff2": "font/woff2",
	".ttf":   "font/ttf",
	".otf":   "font/otf",
	".svg":   "image/svg+xml",
}

func (s *Server) resolveEmbedded(urlPath string) (fs.FS, string, bool) {
	rel, err := url.PathUnescape(urlPath)
	if err != nil || strings.ContainsRune(rel, 0) {
		return nil, "", false
	}
	if m := hljsRe.FindStringSubmatch(rel); len(m) == 3 {
		if m[1] == "core" {
			return s.vendorFS, "hljs/core.js", false
		}
		return s.vendorFS, "hljs/lang/" + m[2] + ".js", false
	}
	if m := vendorPkgRe.FindStringSubmatch(rel); len(m) == 3 {
		switch m[1] {
		case "xterm", "addon-fit", "addon-webgl", "addon-web-links", "addon-unicode11":
			return s.vendorFS, path.Clean(m[1] + "/" + m[2]), false
		default:
			return nil, "", false
		}
	}
	if m := agentMarkRe.FindStringSubmatch(rel); len(m) == 2 {
		return s.iconsFS, "agents/" + m[1], true
	}
	if rel == "/" || rel == "/server" {
		rel = "/index.html"
	}
	cleaned := strings.TrimPrefix(path.Clean("/"+rel), "/")
	if cleaned == "" || strings.HasPrefix(cleaned, "..") {
		return nil, "", false
	}
	return s.publicFS, cleaned, false
}

func (s *Server) serveStatic(w http.ResponseWriter, r *http.Request) {
	fsys, name, isMark := s.resolveEmbedded(r.URL.Path)
	if fsys == nil {
		http.Error(w, "Not found", http.StatusNotFound)
		return
	}
	data, err := fs.ReadFile(fsys, name)
	if err != nil {
		http.Error(w, "Not found", http.StatusNotFound)
		return
	}
	isPage := fsys == s.publicFS && name == "index.html"
	isHTML := fsys == s.publicFS && strings.HasSuffix(name, ".html")
	if isPage {
		s.peers.WhenVouched(6 * time.Second)
	}
	origins := s.peers.PageOrigins()
	if isHTML {
		html := s.icons.WithSprite(string(data))
		if isPage {
			fontsTag := hostcfg.FontsMetaTag(s.allFonts())
			buildID := buildSafeRe.ReplaceAllString(s.cfg.Build.ID, "")
			inject := "<head>\n" +
				`<meta name="tyrant-peer-origins" content="` + strings.Join(origins, " ") + `">` + "\n" +
				`<meta name="tyrant-build" content="` + buildID + `">` + "\n" +
				fontsTag
			html = strings.Replace(html, "<head>", inject, 1)
		}
		data = []byte(html)
	}

	sum := sha256.Sum256(data)
	etag := `"` + base64.RawURLEncoding.EncodeToString(sum[:16]) + `"`
	ext := strings.ToLower(path.Ext(name))
	ct := staticMIME[ext]
	if ct == "" {
		ct = "application/octet-stream"
	}
	cc := "no-cache"
	if fsys == s.publicFS && strings.HasPrefix(name, "fonts/") {
		cc = "public, max-age=31536000, immutable"
	}
	h := w.Header()
	h.Set("Content-Type", ct)
	h.Set("Cache-Control", cc)
	h.Set("ETag", etag)
	if isMark {
		h.Set("Content-Security-Policy", ownFontCSP)
	} else {
		h.Set("Content-Security-Policy", ContentSecurityPolicy(origins))
	}
	setSecHeaders(h, origins)

	if r.Header.Get("If-None-Match") == etag {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	h.Set("Content-Length", strconv.Itoa(len(data)))
	w.WriteHeader(http.StatusOK)
	if r.Method == http.MethodHead {
		return
	}
	_, _ = w.Write(data)
}

func (s *Server) allFonts() []hostcfg.FontPack {
	bundled := hostcfg.ScanEmbeddedFonts(s.publicFS, "fonts", "/fonts")
	owner, filesMap := scanOwnerFonts(filepath.Join(s.cfg.ConfigDir, "fonts"))
	s.ownFontMu.Lock()
	s.ownFontsAt = time.Now()
	s.ownFontFiles = filesMap
	s.ownFontMu.Unlock()

	seen := map[string]bool{}
	var merged []hostcfg.FontPack
	for _, p := range owner {
		seen[p.ID] = true
		merged = append(merged, p)
	}
	for _, p := range bundled {
		if !seen[p.ID] {
			merged = append(merged, p)
		}
	}
	sort.Slice(merged, func(i, j int) bool { return merged[i].Label < merged[j].Label })
	return merged
}

func scanOwnerFonts(dir string) ([]hostcfg.FontPack, map[string]string) {
	filesMap := map[string]string{}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, filesMap
	}
	var packs []hostcfg.FontPack
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		packDir := filepath.Join(dir, e.Name())
		raw, err := os.ReadFile(filepath.Join(packDir, "font.json"))
		if err != nil {
			continue
		}
		var rp struct {
			ID      string `json:"id"`
			Label   string `json:"label"`
			Family  string `json:"family"`
			Preview string `json:"preview"`
			Faces   []struct {
				File   string `json:"file"`
				Weight any    `json:"weight"`
				Style  string `json:"style"`
				Format string `json:"format"`
			} `json:"faces"`
		}
		if json.Unmarshal(raw, &rp) != nil || rp.ID == "" || rp.Family == "" {
			continue
		}
		if rp.Label == "" {
			rp.Label = rp.ID
		}
		fp := hostcfg.FontPack{ID: rp.ID, Label: rp.Label, Family: rp.Family, Owner: true}
		for _, f := range rp.Faces {
			if f.File == "" || strings.ContainsAny(f.File, `/\`) {
				continue
			}
			full := filepath.Join(packDir, f.File)
			fi, err := os.Stat(full)
			if err != nil || !fi.Mode().IsRegular() {
				continue
			}
			key := "/fonts-own/" + e.Name() + "/" + f.File
			filesMap[key] = full
			v := fmt.Sprintf("%x-%x", fi.Size(), fi.ModTime().UnixMilli())
			fp.Faces = append(fp.Faces, hostcfg.FontFace{
				URL:    key + "?v=" + v,
				Weight: f.Weight,
				Style:  f.Style,
				Format: f.Format,
			})
		}
		if rp.Preview != "" && !strings.ContainsAny(rp.Preview, `/\`) {
			full := filepath.Join(packDir, rp.Preview)
			if fi, err := os.Stat(full); err == nil && fi.Mode().IsRegular() {
				key := "/fonts-own/" + e.Name() + "/" + rp.Preview
				filesMap[key] = full
				v := fmt.Sprintf("%x-%x", fi.Size(), fi.ModTime().UnixMilli())
				fp.Preview = key + "?v=" + v
			}
		}
		if len(fp.Faces) > 0 {
			packs = append(packs, fp)
		}
	}
	return packs, filesMap
}

func (s *Server) serveOwnFont(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Origin") != "" && !originMatches(r) {
		http.Error(w, "Forbidden", http.StatusForbidden)
		return
	}
	if r.Header.Get("Sec-Fetch-Site") == "cross-site" {
		http.Error(w, "Forbidden", http.StatusForbidden)
		return
	}
	m := ownFontRe.FindStringSubmatch(r.URL.Path)
	if len(m) != 3 {
		http.Error(w, "Not found", http.StatusNotFound)
		return
	}
	name, err := url.PathUnescape(m[2])
	if err != nil || strings.ContainsAny(name, "\x00/\\") || strings.HasPrefix(name, ".") {
		http.Error(w, "Not found", http.StatusNotFound)
		return
	}
	ct, ok := ownFontTypes[strings.ToLower(filepath.Ext(name))]
	if !ok {
		http.Error(w, "Not found", http.StatusNotFound)
		return
	}
	key := "/fonts-own/" + m[1] + "/" + name
	s.ownFontMu.Lock()
	file, found := s.ownFontFiles[key]
	stale := time.Since(s.ownFontsAt) > 3*time.Second
	s.ownFontMu.Unlock()
	if !found && stale {
		s.allFonts()
		s.ownFontMu.Lock()
		file, found = s.ownFontFiles[key]
		s.ownFontMu.Unlock()
	}
	if !found {
		http.Error(w, "Not found", http.StatusNotFound)
		return
	}
	f, err := os.Open(file)
	if err != nil {
		http.Error(w, "Not found", http.StatusNotFound)
		return
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil || !fi.Mode().IsRegular() || fi.Size() > ownFontMaxBytes {
		http.Error(w, "Not found", http.StatusNotFound)
		return
	}
	v := fmt.Sprintf("%x-%x", fi.Size(), fi.ModTime().UnixMilli())
	etag := `"` + v + `"`
	cc := "no-cache"
	if r.URL.Query().Get("v") == v {
		cc = "public, max-age=31536000, immutable"
	}
	h := w.Header()
	h.Set("Content-Type", ct)
	h.Set("Cache-Control", cc)
	h.Set("ETag", etag)
	h.Set("Content-Security-Policy", ownFontCSP)
	setSecHeaders(h, nil)
	if r.Header.Get("If-None-Match") == etag {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	h.Set("Content-Length", strconv.FormatInt(fi.Size(), 10))
	w.WriteHeader(http.StatusOK)
	if r.Method == http.MethodHead {
		return
	}
	_, _ = io.Copy(w, f)
}
