package supabase

import (
	"context"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/obs"
)

// OpsEvent is one row for ops.events: the fields VERATHEON_APP.md section
// 11 lists and nothing else. Every text field is a code word, an opaque id
// or a statement shape; there is no field a sentence could go in.
type OpsEvent struct {
	At             time.Time `json:"at"`
	Version        string    `json:"version"`
	Machine        string    `json:"machine"`
	WorkspaceID    *string   `json:"workspace_id"`
	CallerKind     string    `json:"caller_kind"`
	Rank           *string   `json:"rank"`
	Verb           string    `json:"verb"`
	Op             *string   `json:"op"`
	Outcome        string    `json:"outcome"`
	Code           string    `json:"code"`
	DurationMS     int64     `json:"duration_ms"`
	RowsReturned   int64     `json:"rows_returned"`
	RowsChanged    int64     `json:"rows_changed"`
	Bytes          int64     `json:"bytes"`
	AnswerBytes    int64     `json:"answer_bytes"`
	StatementShape *string   `json:"statement_shape"`
	LockWaitMS     int64     `json:"lock_wait_ms"`
	PullMS         int64     `json:"pull_ms"`
	ApplyMS        int64     `json:"apply_ms"`
	PushMS         int64     `json:"push_ms"`
	PushRefusals   int       `json:"push_refusals"`
	LockSkipped    bool      `json:"lock_skipped"`
}

// CanSendOps reports whether this machine holds the ops ingest key.
func (c *Client) CanSendOps() bool { return c.opsIngest != "" }

// RecordOpsEvents writes a batch of at most 1000 events through
// record_ops_events with the ops ingest key and returns how many were
// written. One bad event rejects the batch.
func (c *Client) RecordOpsEvents(ctx context.Context, events []OpsEvent) (int, error) {
	if c.opsIngest == "" {
		return 0, obs.E(obs.AccountsUnreachable, "supabase: no ops ingest key on this machine", nil)
	}
	var n int
	if err := c.rpcWith(ctx, c.opsIngest, "record_ops_events", map[string]any{"events": events}, &n); err != nil {
		return 0, err
	}
	return n, nil
}

// Alert kinds ops.alerts accepts.
const (
	AlertDamagedFile           = "damaged_file"
	AlertPushRefusedRepeatedly = "push_refused_repeatedly"
	AlertLockTimeout           = "lock_timeout"
	AlertRestoreTestFailed     = "restore_test_failed"
	AlertStorageUnreachable    = "storage_unreachable"
	// AlertSupportRecordUnfinished: a support change's outcome could not
	// be written to the internal workspace; its started row stands.
	AlertSupportRecordUnfinished = "support_record_unfinished"
)

// RaiseOpsAlert raises an alert, or counts a repeat of an open one, through
// raise_ops_alert with the ops ingest key. workspaceID may be "".
func (c *Client) RaiseOpsAlert(ctx context.Context, kind, workspaceID string) error {
	if c.opsIngest == "" {
		return obs.E(obs.AccountsUnreachable, "supabase: no ops ingest key on this machine", nil)
	}
	return c.rpcWith(ctx, c.opsIngest, "raise_ops_alert", map[string]any{"kind": kind, "workspace_id": nullable(workspaceID)}, nil)
}
