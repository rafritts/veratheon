package checkout

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/host"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/sqlite"
	"github.com/rafritts/veratheon-tyrant/internal/storage"
	"github.com/rafritts/veratheon-tyrant/internal/storage/memlock"
	"github.com/rafritts/veratheon-tyrant/internal/storage/memstore"
)

// When the store has no file, the Missing hook decides: nil lets a write
// make the first file, an error is every caller's answer and nothing is
// uploaded.
func TestMissingHookDecidesWhetherAFirstFileIsMade(t *testing.T) {
	for _, c := range []struct {
		name    string
		missing error
		want    obs.Code
		made    bool
	}{
		{"a new workspace gets its first file", nil, obs.OK, true},
		{"a workspace known to have had a file gets no new one", obs.E(obs.WorkspaceFileMissing, "gone", nil), obs.WorkspaceFileMissing, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			store := memstore.New()
			cache, err := host.New(host.Config{Dir: t.TempDir(), Verify: sqlite.Verify}, store)
			if err != nil {
				t.Fatal(err)
			}
			var asked []string
			m := New(Config{IdleHold: 5 * time.Millisecond}, store, memlock.New(nil), cache, Hooks{
				Missing: func(_ context.Context, id string) error { asked = append(asked, id); return c.missing },
			})
			t.Cleanup(func() {
				ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
				defer cancel()
				m.Close(ctx)
				cache.Close()
			})

			_, err = m.Read(context.Background(), ws, func(context.Context, *sql.Conn) error { return nil })
			wantRead := c.want
			if wantRead == obs.OK {
				wantRead = obs.WorkspaceNotFound
			}
			if obs.CodeOf(err) != wantRead {
				t.Fatalf("read of no file: want %s, got %v", wantRead, err)
			}
			if err := m.Write(context.Background(), ws, add("a")); obs.CodeOf(err) != c.want {
				t.Fatalf("write: want %s, got %v", c.want, err)
			}
			_, herr := store.Head(context.Background(), storage.CurrentKey(ws))
			if made := herr == nil; made != c.made {
				t.Fatalf("file made: want %v, got %v", c.made, made)
			}
			if len(asked) < 2 || asked[0] != ws {
				t.Fatalf("the hook is asked on the read and the write: %v", asked)
			}
			if c.made {
				// Once the file exists the hook is not asked again.
				n := len(asked)
				if err := m.Write(context.Background(), ws, add("b")); err != nil {
					t.Fatal(err)
				}
				if len(asked) != n {
					t.Fatalf("asked again with a file present: %v", asked)
				}
			}
		})
	}
}
