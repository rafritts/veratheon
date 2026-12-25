// Package localws runs Veratheon's workspace engine locally on disk under
// ~/.veratheon/ (or a caller-supplied root) with zero cloud dependencies:
// fsstore for SQLite workspace files, fslock for locking, fsblobs for doc
// bytes, and a local JSON registry for workspace slugs.
package localws

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/rafritts/veratheon/internal/blobs/fsblobs"
	"github.com/rafritts/veratheon/internal/checkout"
	"github.com/rafritts/veratheon/internal/host"
	"github.com/rafritts/veratheon/internal/limits"
	"github.com/rafritts/veratheon/internal/mcp/answer"
	"github.com/rafritts/veratheon/internal/obs"
	"github.com/rafritts/veratheon/internal/sqlite"
	"github.com/rafritts/veratheon/internal/storage"
	"github.com/rafritts/veratheon/internal/storage/fslock"
	"github.com/rafritts/veratheon/internal/storage/fsstore"
	"github.com/rafritts/veratheon/internal/store"
	"github.com/rafritts/veratheon/internal/workspace"
)

// Meta describes one local workspace in the registry.
type Meta struct {
	ID          string    `json:"id"`
	Slug        string    `json:"slug"`
	Name        string    `json:"name"`
	Description string    `json:"description,omitempty"`
	CreatedAt   time.Time `json:"created_at"`
}

type registry struct {
	Workspaces map[string]Meta `json:"workspaces"` // slug -> Meta
}

// Engine holds the local workspace service, stores, signing key, and registry.
type Engine struct {
	root       string
	mu         sync.Mutex
	Store      *fsstore.Store
	Lock       *fslock.Lock
	Blobs      *fsblobs.Store
	ConfirmKey []byte // derived key for record SQL confirmation codes
	Host       *host.Cache
	Check      *checkout.Manager
	Service    *workspace.Service
}

// Open initialises or opens a local Veratheon data directory at root.
func Open(root string) (*Engine, error) {
	abs, err := filepath.Abs(root)
	if err != nil {
		return nil, obs.E(obs.Internal, "localws: abs root", err)
	}
	for _, sub := range []string{"store", "locks", "blobs", "cache"} {
		if err := os.MkdirAll(filepath.Join(abs, sub), 0o700); err != nil {
			return nil, obs.E(obs.StoreUnreachable, "localws: mkdir "+sub, err)
		}
	}
	st, err := fsstore.New(filepath.Join(abs, "store"))
	if err != nil {
		return nil, err
	}
	lk, err := fslock.New(filepath.Join(abs, "locks"), nil)
	if err != nil {
		return nil, err
	}
	bl, err := fsblobs.New(filepath.Join(abs, "blobs"))
	if err != nil {
		return nil, err
	}
	bl.SetMaxSize(limits.ExportBytes)
	secret, err := loadOrCreateSecret(filepath.Join(abs, "workspace.key"))
	if err != nil {
		return nil, err
	}
	cache, err := host.New(host.Config{Dir: filepath.Join(abs, "cache"), Verify: sqlite.Verify}, st)
	if err != nil {
		return nil, err
	}
	chk := checkout.New(checkout.Config{IdleHold: 50 * time.Millisecond}, st, lk, cache, checkout.Hooks{Schema: store.Schema{}})
	svc := workspace.New(workspace.Config{}, chk)
	return &Engine{
		root:       abs,
		Store:      st,
		Lock:       lk,
		Blobs:      bl,
		ConfirmKey: deriveKey(secret, "record confirmation codes"),
		Host:       cache,
		Check:      chk,
		Service:    svc,
	}, nil
}

func deriveKey(secret []byte, purpose string) []byte {
	m := hmac.New(sha256.New, secret)
	_, _ = m.Write([]byte(purpose))
	return m.Sum(nil)
}

// Close releases local workspace resources cleanly.
func (e *Engine) Close(ctx context.Context) error {
	e.Service.Close(ctx)
	e.Check.Close(ctx)
	e.Host.Close()
	return nil
}

// Handler mounts the local signed-download/upload endpoints for fsstore and fsblobs.
func (e *Engine) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.Handle("/fsstore/", e.Store.Handler())
	mux.Handle("/fsblobs/", e.Blobs.Handler())
	return mux
}

// SetBase sets the base HTTP address for signed object and blob URLs.
func (e *Engine) SetBase(base string) {
	e.Store.SetBase(base)
	e.Blobs.SetBase(base)
}

var slugRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)

// Init creates a brand-new local workspace with slug and name and seeds its
// SQLite file immediately so it exists on disk.
func (e *Engine) Init(ctx context.Context, slug, name string) (Meta, error) {
	slug = strings.ToLower(strings.TrimSpace(slug))
	if !slugRe.MatchString(slug) {
		return Meta{}, obs.E(obs.BadRequest, "workspace slug must use lowercase letters, digits, - or _ (1-64 chars)", nil)
	}
	if strings.TrimSpace(name) == "" {
		name = slug
	}
	e.mu.Lock()
	reg, err := e.readRegistryLocked()
	if err != nil {
		e.mu.Unlock()
		return Meta{}, err
	}
	if _, exists := reg.Workspaces[slug]; exists {
		e.mu.Unlock()
		return Meta{}, obs.E(obs.Conflict, "workspace already exists: "+slug, nil)
	}
	meta := Meta{
		ID:        uuid.NewString(),
		Slug:      slug,
		Name:      name,
		CreatedAt: time.Now().UTC(),
	}
	e.mu.Unlock()

	ans := e.Service.Do(ctx, workspace.Request{
		WorkspaceID: meta.ID,
		Credential:  workspace.Credential{Human: true},
		Verb:        "workspace",
		Op:          "init",
	}, workspace.Op{
		Mutates: true,
		Run: func(ctx context.Context, tx *workspace.Tx) (answer.Answer, error) {
			return answer.Answer{Body: "initialized"}, nil
		},
	})
	if ans.Refused() {
		return Meta{}, obs.E(ans.Code(), ans.Refusal.Why, nil)
	}

	e.mu.Lock()
	defer e.mu.Unlock()
	reg, err = e.readRegistryLocked()
	if err != nil {
		return Meta{}, err
	}
	if _, exists := reg.Workspaces[slug]; exists {
		return Meta{}, obs.E(obs.Conflict, "workspace already exists: "+slug, nil)
	}
	reg.Workspaces[slug] = meta
	if err := e.writeRegistryLocked(reg); err != nil {
		return Meta{}, err
	}
	return meta, nil
}

// List returns all local workspaces sorted by slug.
func (e *Engine) List() ([]Meta, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	reg, err := e.readRegistryLocked()
	if err != nil {
		return nil, err
	}
	out := make([]Meta, 0, len(reg.Workspaces))
	for _, m := range reg.Workspaces {
		out = append(out, m)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Slug < out[j].Slug })
	return out, nil
}

// Lookup finds a local workspace by slug or workspace ID.
func (e *Engine) Lookup(slugOrID string) (Meta, bool, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	reg, err := e.readRegistryLocked()
	if err != nil {
		return Meta{}, false, err
	}
	if m, ok := reg.Workspaces[slugOrID]; ok {
		return m, true, nil
	}
	for _, m := range reg.Workspaces {
		if m.ID == slugOrID {
			return m, true, nil
		}
	}
	return Meta{}, false, nil
}

// Export copies a workspace's plain SQLite file out to dstPath.
func (e *Engine) Export(ctx context.Context, slugOrID, dstPath string) error {
	m, ok, err := e.Lookup(slugOrID)
	if err != nil {
		return err
	}
	if !ok {
		return obs.E(obs.NotFound, "no such workspace: "+slugOrID, nil)
	}
	if err := os.MkdirAll(filepath.Dir(dstPath), 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(dstPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	if _, _, err := e.Store.Get(ctx, storage.CurrentKey(m.ID), "", f); err != nil {
		return err
	}
	return f.Sync()
}

func (e *Engine) regPath() string { return filepath.Join(e.root, "registry.json") }

func (e *Engine) readRegistryLocked() (registry, error) {
	reg := registry{Workspaces: map[string]Meta{}}
	b, err := os.ReadFile(e.regPath())
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return reg, nil
		}
		return reg, obs.E(obs.StoreUnreachable, "localws: read registry", err)
	}
	if err := json.Unmarshal(b, &reg); err != nil {
		return reg, obs.E(obs.Internal, "localws: decode registry", err)
	}
	if reg.Workspaces == nil {
		reg.Workspaces = map[string]Meta{}
	}
	return reg, nil
}

func (e *Engine) writeRegistryLocked(reg registry) error {
	b, err := json.MarshalIndent(reg, "", "  ")
	if err != nil {
		return obs.E(obs.Internal, "localws: encode registry", err)
	}
	tmp, err := os.CreateTemp(e.root, ".reg-*")
	if err != nil {
		return obs.E(obs.StoreUnreachable, "localws: temp registry", err)
	}
	name := tmp.Name()
	if _, err := io.WriteString(tmp, string(b)+"\n"); err != nil {
		_ = tmp.Close()
		_ = os.Remove(name)
		return err
	}
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		_ = os.Remove(name)
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		_ = os.Remove(name)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(name)
		return err
	}
	if err := os.Rename(name, e.regPath()); err != nil {
		_ = os.Remove(name)
		return err
	}
	return nil
}

func loadOrCreateSecret(path string) ([]byte, error) {
	b, err := os.ReadFile(path)
	if err == nil {
		raw, derr := hex.DecodeString(strings.TrimSpace(string(b)))
		if derr == nil && len(raw) >= 32 {
			return raw, nil
		}
		return nil, obs.E(obs.Internal, "localws: corrupt workspace.key", derr)
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return nil, obs.E(obs.StoreUnreachable, "localws: read workspace.key", err)
	}
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return nil, err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".wskey-*")
	if err != nil {
		return nil, err
	}
	tmpName := tmp.Name()
	if _, err := io.WriteString(tmp, hex.EncodeToString(raw)+"\n"); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return nil, err
	}
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return nil, err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return nil, err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return nil, err
	}
	if err := os.Rename(tmpName, path); err != nil {
		_ = os.Remove(tmpName)
		return nil, err
	}
	return raw, nil
}
