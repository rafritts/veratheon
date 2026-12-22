// Package localws runs Veratheon's workspace engine locally on disk under
// ~/.veratheon/ (or a caller-supplied root) with zero cloud dependencies:
// fsstore for SQLite workspace files, fslock for locking, fsblobs for doc
// bytes, and a local JSON registry for workspace slugs and one-time codes.
package localws

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/rafritts/veratheon-tyrant/internal/blobs/fsblobs"
	"github.com/rafritts/veratheon-tyrant/internal/checkout"
	"github.com/rafritts/veratheon-tyrant/internal/host"
	"github.com/rafritts/veratheon-tyrant/internal/identity"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/sqlite"
	"github.com/rafritts/veratheon-tyrant/internal/storage"
	"github.com/rafritts/veratheon-tyrant/internal/storage/fslock"
	"github.com/rafritts/veratheon-tyrant/internal/storage/fsstore"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// Meta describes one local workspace in the registry.
type Meta struct {
	ID          string    `json:"id"`
	Slug        string    `json:"slug"`
	Name        string    `json:"name"`
	Description string    `json:"description,omitempty"`
	CreatedAt   time.Time `json:"created_at"`
}

type pendingCode struct {
	WorkspaceID string    `json:"workspace_id"`
	ExpiresAt   time.Time `json:"expires_at"`
}

type registry struct {
	Workspaces map[string]Meta        `json:"workspaces"` // slug -> Meta
	Codes      map[string]pendingCode `json:"codes"`      // codeHash -> pendingCode
}

// Engine holds the local workspace service, stores, signer, and registry.
type Engine struct {
	root    string
	mu      sync.Mutex
	Store   *fsstore.Store
	Lock    *fslock.Lock
	Blobs   *fsblobs.Store
	Signer  *identity.PATSigner
	Host    *host.Cache
	Check   *checkout.Manager
	Service *workspace.Service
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
	secret, err := loadOrCreateSecret(filepath.Join(abs, "pat.key"))
	if err != nil {
		return nil, err
	}
	signer, err := identity.NewPATSigner(secret)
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
		root:    abs,
		Store:   st,
		Lock:    lk,
		Blobs:   bl,
		Signer:  signer,
		Host:    cache,
		Check:   chk,
		Service: svc,
	}, nil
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

// Init creates a brand-new local workspace with slug and name and seeds its
// SQLite file immediately so it exists on disk.
func (e *Engine) Init(ctx context.Context, slug, name string) (Meta, error) {
	slug = strings.ToLower(strings.TrimSpace(slug))
	if slug == "" || strings.ContainsAny(slug, "/\\ ..") {
		return Meta{}, obs.E(obs.BadRequest, "workspace slug must be a simple name", nil)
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
		Credential:  workspace.Credential{HumanID: "local-owner"},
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
	f, err := os.Create(dstPath)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	if _, _, err := e.Store.Get(ctx, storage.CurrentKey(m.ID), "", f); err != nil {
		return err
	}
	return f.Sync()
}

// RecordCode implements library.Recorder using a 5-minute code TTL.
func (e *Engine) RecordCode(ctx context.Context, codeHash, workspaceID string) (time.Time, error) {
	exp := time.Now().UTC().Add(5 * time.Minute)
	if err := e.StoreCode(ctx, codeHash, workspaceID, exp); err != nil {
		return time.Time{}, err
	}
	return exp, nil
}

// StoreCode records a one-time code hash for workspaceID until expiresAt.
func (e *Engine) StoreCode(ctx context.Context, codeHash, workspaceID string, expiresAt time.Time) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	reg, err := e.readRegistryLocked()
	if err != nil {
		return err
	}
	reg.Codes[codeHash] = pendingCode{WorkspaceID: workspaceID, ExpiresAt: expiresAt}
	return e.writeRegistryLocked(reg)
}

// PeekCode implements server.Redeemer without spending the code.
func (e *Engine) PeekCode(ctx context.Context, codeHash string) (string, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	reg, err := e.readRegistryLocked()
	if err != nil {
		return "", err
	}
	pc, ok := reg.Codes[codeHash]
	if !ok || time.Now().After(pc.ExpiresAt) {
		return "", obs.E(obs.CodeExpired, "localws: code not found or lapsed", nil)
	}
	return pc.WorkspaceID, nil
}

// ConsumeCode implements server.Redeemer and removes the spent code.
func (e *Engine) ConsumeCode(ctx context.Context, codeHash string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	reg, err := e.readRegistryLocked()
	if err != nil {
		return err
	}
	delete(reg.Codes, codeHash)
	return e.writeRegistryLocked(reg)
}

func (e *Engine) regPath() string { return filepath.Join(e.root, "registry.json") }

func (e *Engine) readRegistryLocked() (registry, error) {
	reg := registry{Workspaces: map[string]Meta{}, Codes: map[string]pendingCode{}}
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
	if reg.Codes == nil {
		reg.Codes = map[string]pendingCode{}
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
	_ = tmp.Sync()
	_ = tmp.Close()
	return os.Rename(name, e.regPath())
}

func loadOrCreateSecret(path string) ([]byte, error) {
	if b, err := os.ReadFile(path); err == nil {
		raw, err := hex.DecodeString(strings.TrimSpace(string(b)))
		if err == nil && len(raw) >= 32 {
			return raw, nil
		}
	}
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return nil, err
	}
	if err := os.WriteFile(path, []byte(hex.EncodeToString(raw)+"\n"), 0o600); err != nil {
		return nil, err
	}
	return raw, nil
}
