// Package sessions manages owned tmux sessions (listing, previews, agent
// detection, creation, renaming, killing, window selection, and stale size cleanup).
package sessions

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/rafritts/veratheon-tyrant/internal/mux/agenthub"
	"github.com/rafritts/veratheon-tyrant/internal/mux/agents"
	"github.com/rafritts/veratheon-tyrant/internal/mux/attention"
	"github.com/rafritts/veratheon-tyrant/internal/mux/preview"
	"github.com/rafritts/veratheon-tyrant/internal/mux/tmux"
)

const (
	previewHistory = 30
	listCacheTTL   = 700 * time.Millisecond
	keyAlphabet    = "abcdefghijklmnopqrstuvwxyz0123456789"
)

var (
	IDRe   = regexp.MustCompile(`^\$\d+$`)
	NameRe = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
	KeyRe  = regexp.MustCompile(`^[a-z0-9]{10}$`)
	WinRe  = regexp.MustCompile(`^\d{1,4}$`)
	TagRe  = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,32}$`)
)

// Error represents a domain error with an HTTP status code.
type Error struct {
	Status  int
	Message string
}

func (e *Error) Error() string { return e.Message }

// AgentInfo is the serialized agent badge on a session row.
type AgentInfo struct {
	ID        string  `json:"id"`
	Label     string  `json:"label"`
	Icon      string  `json:"icon"`
	IconLight string  `json:"iconLight,omitempty"`
	Scale     float64 `json:"scale,omitempty"`
}

// Session is one row in GET /api/sessions.
type Session struct {
	ID        string           `json:"id"`
	Name      string           `json:"name"`
	Attached  int              `json:"attached"`
	Created   int64            `json:"created"`
	Activity  int64            `json:"activity"`
	Bell      bool             `json:"bell"`
	Command   string           `json:"command"`
	Path      string           `json:"path"`
	Cwd       string           `json:"-"`
	Agent     *AgentInfo       `json:"agent"`
	Title     *string          `json:"title"`
	Preview   []string         `json:"preview"`
	Attention *attention.State `json:"attention"`
	Label     *string          `json:"label"`
}

// ListResult is the payload returned by Store.List.
type ListResult struct {
	Now      int64     `json:"now"`
	Sessions []Session `json:"sessions"`
}

// CreateInput holds parameters for creating a new tmux session.
type CreateInput struct {
	Name string `json:"name"`
	Cwd  string `json:"cwd"`
	Cmd  string `json:"cmd"`
}

// Created is returned after creating a new session.
type Created struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// Store owns tmux session lifecycle and metadata queries.
type Store struct {
	tmux       *tmux.Client
	tag        string
	home       string
	hostShort  string
	markScales map[string]float64
	attention  *attention.Tracker
	hub        *agenthub.Hub
	previews   *preview.Sticky

	cacheMu sync.Mutex
	cacheAt time.Time
	cache   *ListResult
}

// Config configures a session Store.
type Config struct {
	Tmux       *tmux.Client
	Tag        string
	Home       string
	MarkScales map[string]float64
	Attention  *attention.Tracker
	Hub        *agenthub.Hub
}

// NewStore creates a session Store.
func NewStore(cfg Config) *Store {
	tag := cfg.Tag
	if tag == "" {
		tag = "main"
	}
	home := cfg.Home
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	hn, _ := os.Hostname()
	hn = strings.TrimSuffix(hn, ".local")
	hostShort := strings.ToLower(strings.Split(hn, ".")[0])
	return &Store{
		tmux:       cfg.Tmux,
		tag:        tag,
		home:       home,
		hostShort:  hostShort,
		markScales: cfg.MarkScales,
		attention:  cfg.Attention,
		hub:        cfg.Hub,
		previews:   preview.NewSticky(0),
	}
}

// NewSessionKey generates a 10-character lowercase alphanumeric session key.
func NewSessionKey() string {
	b := make([]byte, 10)
	_, _ = rand.Read(b)
	for i := range b {
		b[i] = keyAlphabet[int(b[i])%len(keyAlphabet)]
	}
	return string(b)
}

// InvalidateCache clears the short-lived session list cache.
func (s *Store) InvalidateCache() {
	s.cacheMu.Lock()
	s.cache = nil
	s.cacheMu.Unlock()
}

// Has reports whether tmux session id exists and carries our @veratheon or @tyrant tag.
func (s *Store) Has(ctx context.Context, id string) bool {
	if !IDRe.MatchString(id) {
		return false
	}
	if out, err := s.tmux.Run(ctx, []string{"show-options", "-qv", "-t", id + ":", "@veratheon"}, tmux.RunOpts{}); err == nil && strings.TrimSpace(out) == s.tag {
		return true
	}
	if out, err := s.tmux.Run(ctx, []string{"show-options", "-qv", "-t", id + ":", "@tyrant"}, tmux.RunOpts{}); err == nil && strings.TrimSpace(out) == s.tag {
		return true
	}
	return false
}

// Owned returns rows [session_id, fields...] for all owned sessions.
func (s *Store) Owned(ctx context.Context, fields ...string) ([][]string, error) {
	allFields := append([]string{"session_id", "@veratheon", "@tyrant"}, fields...)
	rows, err := s.tmux.RunFields(ctx, []string{"list-sessions"}, allFields)
	if err != nil {
		if tmux.IsNoServer(err) {
			return nil, nil
		}
		return nil, err
	}
	globalV, _ := s.tmux.Run(ctx, []string{"show-options", "-gqv", "@veratheon"}, tmux.RunOpts{})
	globalT, _ := s.tmux.Run(ctx, []string{"show-options", "-gqv", "@tyrant"}, tmux.RunOpts{})
	gMatch := strings.TrimSpace(globalV) == s.tag || strings.TrimSpace(globalT) == s.tag

	var out [][]string
	for _, r := range rows {
		if len(r) < 3 || !IDRe.MatchString(r[0]) {
			continue
		}
		if r[1] != s.tag && r[2] != s.tag {
			continue
		}
		if gMatch && !s.Has(ctx, r[0]) {
			continue
		}
		row := append([]string{r[0]}, r[3:]...)
		out = append(out, row)
	}
	return out, nil
}

// OwnedIDs returns the tmux session IDs owned by this host.
func (s *Store) OwnedIDs(ctx context.Context) ([]string, error) {
	rows, err := s.Owned(ctx)
	if err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(rows))
	for _, r := range rows {
		ids = append(ids, r[0])
	}
	return ids, nil
}

// SessionKeys returns tmux session ID -> stable 10-char agent key, creating one if absent.
func (s *Store) SessionKeys(ctx context.Context) (map[string]string, error) {
	rows, err := s.Owned(ctx, "@veratheon_key", "@tyrant_key")
	if err != nil {
		return nil, err
	}
	keys := make(map[string]string, len(rows))
	for _, r := range rows {
		id := r[0]
		key := ""
		if len(r) > 1 && KeyRe.MatchString(r[1]) {
			key = r[1]
		} else if len(r) > 2 && KeyRe.MatchString(r[2]) {
			key = r[2]
		}
		if key == "" {
			key = NewSessionKey()
			_, _ = s.tmux.Run(ctx, []string{"set-option", "-t", id + ":", "@veratheon_key", key}, tmux.RunOpts{})
			_, _ = s.tmux.Run(ctx, []string{"set-option", "-t", id + ":", "@tyrant_key", key}, tmux.RunOpts{})
		}
		keys[id] = key
	}
	return keys, nil
}

// CleanTitle strips spinner/status glyphs and suppresses default host/path/agent titles.
func CleanTitle(raw, hostShort string, ag *agents.Agent) *string {
	trimmed := strings.TrimSpace(raw)
	if strings.HasPrefix(trimmed, "~") || strings.HasPrefix(trimmed, "/") {
		return nil
	}
	t := strings.TrimLeftFunc(trimmed, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsNumber(r)
	})
	t = strings.Join(strings.Fields(t), " ")
	if t == "" {
		return nil
	}
	low := strings.ToLower(t)
	if hostShort != "" && (strings.HasPrefix(low, hostShort) || strings.Contains(low, "@"+hostShort)) {
		return nil
	}
	if ag != nil {
		if low == strings.ToLower(ag.Label) || low == ag.ID {
			return nil
		}
		for _, b := range ag.Bins {
			if low == b {
				return nil
			}
		}
	}
	if len(t) > 120 {
		t = t[:120]
	}
	return &t
}

// Create starts a new owned tmux session, tagging it with @veratheon, @tyrant, and stable keys.
func (s *Store) Create(ctx context.Context, in CreateInput) (Created, error) {
	if in.Name != "" && !NameRe.MatchString(in.Name) {
		return Created{}, &Error{Status: 400, Message: "Name may only contain letters, digits, _ and -"}
	}
	dir := expandHome(strings.TrimSpace(in.Cwd), s.home)
	fi, err := os.Stat(dir)
	if err != nil {
		return Created{}, &Error{Status: 400, Message: "No such directory: " + in.Cwd}
	}
	if !fi.IsDir() {
		return Created{}, &Error{Status: 400, Message: "Not a directory: " + in.Cwd}
	}
	rb := make([]byte, 6)
	_, _ = rand.Read(rb)
	sname := in.Name
	if sname == "" {
		sname = fmt.Sprintf("veratheon-new-%x", rb)
	}
	key := NewSessionKey()
	args := []string{"new-session", "-d", "-P", "-F", tmux.FieldsFormat([]string{"session_id", "session_name"})}
	useEnvFlag := s.tmux.VersionAtLeast(3, 2)
	if useEnvFlag {
		args = append(args, "-e", "VERATHEON_SESSION="+key, "-e", "TYRANT_SESSION="+key)
	}
	args = append(args, "-s", sname, "-c", dir,
		";", "set-option", "-t", "="+sname+":", "@veratheon", s.tag,
		";", "set-option", "-t", "="+sname+":", "@tyrant", s.tag,
		";", "set-option", "-t", "="+sname+":", "@veratheon_key", key,
		";", "set-option", "-t", "="+sname+":", "@tyrant_key", key)
	if !useEnvFlag {
		args = append(args,
			";", "set-environment", "-t", "="+sname+":", "VERATHEON_SESSION", key,
			";", "set-environment", "-t", "="+sname+":", "TYRANT_SESSION", key)
	}
	out, err := s.tmux.Run(ctx, args, tmux.RunOpts{StartsServer: true})
	if err != nil {
		var re *tmux.ExecError
		if errors.As(err, &re) && strings.Contains(strings.ToLower(re.Stderr), "duplicate session") {
			return Created{}, &Error{Status: 409, Message: fmt.Sprintf("A session named %q already exists", in.Name)}
		}
		return Created{}, &Error{Status: 500, Message: "Could not start a new session"}
	}
	rows := tmux.ParseFields([]byte(out))
	if len(rows) == 0 || len(rows[0]) < 2 || !IDRe.MatchString(rows[0][0]) {
		return Created{}, &Error{Status: 500, Message: "Could not start a new session"}
	}
	id, sessionName := rows[0][0], rows[0][1]
	if in.Name == "" {
		num := id[1:]
		if _, err := s.tmux.Run(ctx, []string{"rename-session", "-t", id + ":", num}, tmux.RunOpts{}); err == nil {
			sessionName = num
		}
	}
	if cmd := strings.TrimSpace(in.Cmd); cmd != "" {
		_, _ = s.tmux.Run(ctx, []string{"send-keys", "-t", id, "-l", "--", cmd}, tmux.RunOpts{})
		_, _ = s.tmux.Run(ctx, []string{"send-keys", "-t", id, "Enter"}, tmux.RunOpts{})
	}
	if s.hub != nil {
		s.hub.SetLine(id, "clean")
	}
	s.InvalidateCache()
	if s.attention != nil {
		s.attention.Refresh()
	}
	return Created{ID: id, Name: sessionName}, nil
}

// Rename changes an owned session's tmux name.
func (s *Store) Rename(ctx context.Context, id, name string) error {
	if !NameRe.MatchString(name) {
		return &Error{Status: 400, Message: "Name may only contain letters, digits, _ and -"}
	}
	if _, err := s.tmux.Run(ctx, []string{"rename-session", "-t", id, "--", name}, tmux.RunOpts{}); err != nil {
		var re *tmux.ExecError
		if errors.As(err, &re) && strings.Contains(strings.ToLower(re.Stderr), "duplicate") {
			return &Error{Status: 409, Message: fmt.Sprintf("A session named %q already exists", name)}
		}
		return &Error{Status: 409, Message: "Could not rename the session"}
	}
	s.InvalidateCache()
	return nil
}

// Kill terminates a tmux session.
func (s *Store) Kill(ctx context.Context, id string) error {
	if _, err := s.tmux.Run(ctx, []string{"kill-session", "-t", id}, tmux.RunOpts{}); err != nil {
		return &Error{Status: 404, Message: "That session no longer exists"}
	}
	s.InvalidateCache()
	return nil
}

// CaptureText captures up to 2000 lines of scrollback as joined plain text.
func (s *Store) CaptureText(ctx context.Context, id string) (string, error) {
	out, err := s.tmux.Run(ctx, []string{"capture-pane", "-p", "-J", "-S", "-2000", "-t", id}, tmux.RunOpts{})
	if err != nil {
		return "", &Error{Status: 404, Message: "That session no longer exists"}
	}
	return strings.TrimRightFunc(out, unicode.IsSpace) + "\n", nil
}

// SelectWindow switches the active tmux window in session id.
func (s *Store) SelectWindow(ctx context.Context, id, index string) error {
	if !WinRe.MatchString(index) {
		return &Error{Status: 400, Message: "Bad window"}
	}
	if _, err := s.tmux.Run(ctx, []string{"select-window", "-t", id + ":" + index}, tmux.RunOpts{}); err != nil {
		return &Error{Status: 404, Message: "No such window"}
	}
	return nil
}

// ReleaseStaleSizes unsets window-size manual options left behind by a previous run.
func (s *Store) ReleaseStaleSizes(ctx context.Context) {
	ids, err := s.OwnedIDs(ctx)
	if err != nil {
		return
	}
	for _, id := range ids {
		rows, err := s.tmux.RunFields(ctx, []string{"list-windows", "-t", id}, []string{"window_id"})
		if err != nil {
			continue
		}
		for _, r := range rows {
			if len(r) > 0 && r[0] != "" {
				_, _ = s.tmux.Run(ctx, []string{"set-option", "-w", "-u", "-t", r[0], "window-size"}, tmux.RunOpts{})
			}
		}
	}
}

func tildePath(cwd, home string) string {
	if cwd == home {
		return "~"
	}
	if home != "" && strings.HasPrefix(cwd, home+"/") {
		return "~" + cwd[len(home):]
	}
	return cwd
}

func expandHome(p, home string) string {
	if p == "" || p == "~" {
		return home
	}
	if strings.HasPrefix(p, "~/") {
		return filepath.Join(home, p[2:])
	}
	if filepath.IsAbs(p) {
		return filepath.Clean(p)
	}
	return filepath.Join(home, p)
}
