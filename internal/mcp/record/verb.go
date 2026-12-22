// Package record is the record verb: a bot works with tables in SQL,
// safely. See VERATHEON_APP.md section 6 ("Running a bot's SQL") and, in
// section 5, "Concurrent writers", "Risky changes", "History of data" and
// "Custody, groups and Grants".
//
// SQL is an argument, not an interface. Every statement is checked by the
// authorizer (internal/sqlguard) while SQLite prepares it, against the
// caller's Grants; it runs under a time limit; what it read and changed is
// reported back as ground truth. A select answers with a view of the
// result that fits in working memory, never the pile. A change answers with
// the status block, records every changed row and every change of shape in
// the same transaction, and a risky one is previewed and needs a second,
// confirming call.
package record

import (
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/blobs"
	"github.com/rafritts/veratheon-tyrant/internal/identity"
	"github.com/rafritts/veratheon-tyrant/internal/limits"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
)

// callLimit is the time one call's statements may run (section 6, "The
// limits"). A variable only so tests can shorten it.
var callLimit = limits.CallSeconds * time.Second

// fileLimit is the time an export, a load or a SQL file may run (section
// 6: "Each runs with a 60-second limit"). A variable only so tests can
// shorten it.
var fileLimit = limits.LongCallSeconds * time.Second

// New returns the record verb without blob storage: export, load and SQL
// files answer that this door cannot carry files.
func New(signer *identity.PATSigner) verb.Verb { return NewWithFiles(signer, nil) }

// NewWithFiles returns the record verb. The key for confirmation codes is
// derived from the PAT signing secret, so any machine can check a code
// another made. files is where exports are written and uploads read.
func NewWithFiles(signer *identity.PATSigner, files blobs.Store) verb.Verb {
	r := &records{key: signer.DeriveKey("record confirmation codes"), files: files}
	return verb.Verb{
		Name:    "record",
		Summary: "Tables in SQL, under your Grants: record op=sql sql=…",
		Forms: "SQL here is SQLite's. " + RequestIDRule + " Values are shown whole while the answer fits; past that the longest are cut and named, with the call that reads them. " +
			"The shape pragmas (table_info, table_xinfo, index_list, index_info, foreign_key_list, also as pragma_foreign_key_list('t')) work on a table you can read.",
		Ops: []verb.Op{r.sqlOp(), tablesOp, describeOp, statusOp, historyOp, r.undoOp(), r.exportOp(), r.loadOp()},
	}
}

// RequestIDRule is when a request_id is needed, said the same way in the
// briefing, record op=help and every refusal for a missing one: when
// nothing said it before the refusal, every bot paid one refused call the
// first time it changed a table. The id is the
// bot's own so that a retry after a lost reply carries the same one; one
// the server made up could not protect that retry.
const RequestIDRule = "A change (record op=sql, op=load, op=undo) carries a request_id you choose, new for each change and the same on a retry, so it never applies twice; a read needs none."

type records struct {
	key   []byte
	files blobs.Store // nil on a door that carries no files
}
