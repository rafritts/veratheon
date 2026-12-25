// Package hostcfg persists this host's identity, display colour, per-device
// synced settings, bundled/owner font manifests, and the inline SVG icon sprite.
package hostcfg

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"unicode"
)

const InterfaceVersion = 2

var (
	hostIDRe   = regexp.MustCompile(`^[A-Za-z0-9_-]{8,64}$`)
	HostColors = []string{"red", "orange", "yellow", "green", "teal", "blue", "purple", "pink"}
)

type hostFile struct {
	ID    string `json:"id"`
	Name  string `json:"name,omitempty"`
	Color string `json:"color,omitempty"`
}

// Host holds this host's stable random ID, display name, and colour.
type Host struct {
	mu             sync.Mutex
	dir            string
	id             string
	configuredName string
	color          string
}

// ValidHostID reports whether s is a well-formed host identifier.
func ValidHostID(s string) bool { return hostIDRe.MatchString(s) }

// DefaultConfigDir returns ~/.veratheon (or $VERATHEON_HOME / $VERATHEON_CONFIG_DIR).
func DefaultConfigDir() string {
	if v := os.Getenv("VERATHEON_HOME"); v != "" {
		return v
	}
	if v := os.Getenv("VERATHEON_CONFIG_DIR"); v != "" {
		return v
	}
	h, _ := os.UserHomeDir()
	return filepath.Join(h, ".veratheon")
}

// TildePath replaces a leading home directory prefix with ~.
func TildePath(p, home string) string {
	if p == "" {
		return ""
	}
	if p == home {
		return "~"
	}
	if home != "" && strings.HasPrefix(p, home+"/") {
		return "~" + p[len(home):]
	}
	return p
}

// DefaultName returns the short local hostname.
func DefaultName() string {
	h, _ := os.Hostname()
	h = strings.TrimSuffix(h, ".local")
	if i := strings.IndexByte(h, '.'); i > 0 {
		h = h[:i]
	}
	if h == "" {
		return "host"
	}
	return h
}

// CleanName validates and trims a display name (empty string resets to default).
func CleanName(v string) (string, bool) {
	s := strings.TrimSpace(v)
	if len([]rune(s)) > 64 {
		return "", false
	}
	for _, r := range s {
		if unicode.Is(unicode.Cc, r) || unicode.Is(unicode.Cf, r) {
			return "", false
		}
	}
	return s, true
}

// CleanColor validates a host colour name (empty string means none).
func CleanColor(v string) (string, bool) {
	if v == "" {
		return "", true
	}
	for _, c := range HostColors {
		if c == v {
			return c, true
		}
	}
	return "", false
}

// LoadHost loads or creates host.json under dir.
func LoadHost(dir string) *Host {
	var hf hostFile
	_ = ReadJSON(dir, "host.json", &hf)
	if !hostIDRe.MatchString(hf.ID) {
		b := make([]byte, 12)
		_, _ = rand.Read(b)
		hf.ID = base64.RawURLEncoding.EncodeToString(b)
		_ = WriteJSON(dir, "host.json", hf)
	}
	name, _ := CleanName(hf.Name)
	col, _ := CleanColor(hf.Color)
	return &Host{dir: dir, id: hf.ID, configuredName: name, color: col}
}

func (h *Host) ID() string { return h.id }

func (h *Host) Name() string {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.configuredName != "" {
		return h.configuredName
	}
	return DefaultName()
}

func (h *Host) Color() string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.color
}

func (h *Host) SetName(v string) bool {
	n, ok := CleanName(v)
	if !ok {
		return false
	}
	h.mu.Lock()
	h.configuredName = n
	hf := hostFile{ID: h.id, Name: h.configuredName, Color: h.color}
	_ = WriteJSON(h.dir, "host.json", hf)
	h.mu.Unlock()
	return true
}

func (h *Host) SetColor(v string) bool {
	c, ok := CleanColor(v)
	if !ok {
		return false
	}
	h.mu.Lock()
	h.color = c
	hf := hostFile{ID: h.id, Name: h.configuredName, Color: h.color}
	_ = WriteJSON(h.dir, "host.json", hf)
	h.mu.Unlock()
	return true
}

// Info returns the public host JSON object expected by the web client and peers.
func (h *Host) Info(buildID string, committedAt int64) map[string]any {
	return map[string]any{
		"id":          h.ID(),
		"name":        h.Name(),
		"color":       h.Color(),
		"interface":   InterfaceVersion,
		"build":       buildID,
		"committedAt": committedAt,
	}
}

// ReadJSON reads dir/name into dst if present.
func ReadJSON(dir, name string, dst any) error {
	b, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		return err
	}
	return json.Unmarshal(b, dst)
}

// WriteJSON atomically writes v as pretty JSON to dir/name (mode 0600).
func WriteJSON(dir, name string, v any) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	b = append(b, '\n')
	tmp, err := os.CreateTemp(dir, "."+name+".*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(b); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return err
	}
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	if err := os.Rename(tmpName, filepath.Join(dir, name)); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	return nil
}
