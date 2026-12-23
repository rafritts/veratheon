package localws

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/note"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

func TestInitWriteExport(t *testing.T) {
	root := t.TempDir()
	eng, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = eng.Close(ctx)
	})

	ctx := context.Background()
	meta, err := eng.Init(ctx, "demo-ws", "Demo Workspace")
	if err != nil {
		t.Fatal(err)
	}
	list, err := eng.List()
	if err != nil || len(list) != 1 || list[0].ID != meta.ID {
		t.Fatalf("list: %+v, %v", list, err)
	}

	// Exercise a real Veratheon note write through workspace.Service backed by fsstore + fslock.
	nv := note.New(eng.Blobs)
	op, ok := nv.Find("write")
	if !ok {
		t.Fatal("note write op missing")
	}
	work, err := op.Build(verb.Args{"path": "general/hello.md", "title": "Hello", "body": "world"})
	if err != nil {
		t.Fatalf("build note write: %v", err)
	}
	ans := eng.Service.Do(ctx, workspace.Request{
		WorkspaceID: meta.ID,
		Credential:  workspace.Credential{HumanID: "local-owner"},
		Verb:        "note",
		Op:          "write",
	}, workspace.Op{Mutates: op.Mutates || work.Mutates, Run: work.Run})
	if ans.Refused() {
		t.Fatalf("note write refused: %s", ans.Render())
	}

	dst := filepath.Join(t.TempDir(), "exported.sqlite")
	if err := eng.Export(ctx, "demo-ws", dst); err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(dst)
	if err != nil || st.Size() == 0 {
		t.Fatalf("exported file invalid: %v", err)
	}
}
