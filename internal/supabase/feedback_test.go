package supabase

import (
	"context"
	"testing"

	"github.com/rafritts/veratheon-tyrant/internal/obs"
)

func TestRecordFeedbackUsesTheOpsIngestKey(t *testing.T) {
	c, seen := fake(t, 200, `17`)
	c.opsIngest = "ops-ingest-jwt"
	id, err := c.RecordFeedback(context.Background(), Feedback{Version: "dev", WorkspaceID: wsID, CallerKind: "bot", Rank: "librarian", Verb: "note", Body: "it made me guess"})
	if err != nil || id != 17 {
		t.Fatalf("id %d err %v", id, err)
	}
	if seen.Path != "/rest/v1/rpc/record_ops_feedback" || seen.Bearer != "ops-ingest-jwt" {
		t.Fatalf("sent %s with %s", seen.Path, seen.Bearer)
	}
	for k, want := range map[string]any{"version": "dev", "workspace_id": wsID, "caller_kind": "bot", "rank": "librarian", "verb": "note", "body": "it made me guess", "outcome": nil} {
		if seen.Body[k] != want {
			t.Errorf("%s = %v, want %v", k, seen.Body[k], want)
		}
	}
	if _, ok := seen.Body["name"]; ok {
		t.Error("a bot's name must never be sent")
	}
}

func TestRecordFeedbackWithoutAKey(t *testing.T) {
	c, _ := fake(t, 200, `1`)
	_, err := c.RecordFeedback(context.Background(), Feedback{Body: "x"})
	wantCode(t, err, obs.AccountsUnreachable)
}

func TestRecordFeedbackUnreachable(t *testing.T) {
	c, _ := fake(t, 503, `{}`)
	c.opsIngest = "k"
	_, err := c.RecordFeedback(context.Background(), Feedback{Body: "x"})
	wantCode(t, err, obs.AccountsUnreachable)
}
