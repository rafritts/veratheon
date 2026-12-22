package note

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"strings"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/blobs"
	"github.com/rafritts/veratheon-tyrant/internal/grants"
	"github.com/rafritts/veratheon-tyrant/internal/limits"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/grantcheck"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/itempath"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/roster"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/upload"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// note op=load files many notes from one uploaded JSON lines file, all or
// nothing, shaped like record op=load: a first call with size= returns an
// upload address, the second loads the file. Every note goes through what
// note op=write mode=create does, by the same code (fields.go, session,
// propose, check, keep); see VERATHEON_APP.md section 5, "Loading many
// notes".

// loadLimit is the time one load may run. A variable only so tests can
// shorten it.
var loadLimit = limits.LongCallSeconds * time.Second

func loadOp(files blobs.Store) verb.Op {
	return verb.Op{
		Name: "load",
		Summary: "File many notes from one uploaded JSON lines file, all or nothing, one undo: a line is {\"path\", \"title\"?, \"body\", \"sources\"?}. " +
			"Send size= first for an upload address, then file=. dry_run checks every note without filing any.",
		Example: []string{"size", "40960", "into", "general/imported/"},
		Args: []verb.Arg{
			{Name: "file", Type: verb.String, Summary: "The uploaded file's id."},
			{Name: "size", Type: verb.Integer, Summary: "To get an upload address: the file's size in bytes."},
			{Name: "into", Type: verb.String, Summary: "A folder every path in the file is taken under, such as general/imported/. Leave it out when the paths are whole."},
			declareArg,
		},
		Build: func(args verb.Args) (verb.Work, error) { return buildLoad(args, files) },
	}
}

type loadArgs struct {
	file, into, declare string
}

func buildLoad(args verb.Args, files blobs.Store) (verb.Work, error) {
	var l loadArgs
	var err error
	if l.file, err = args.String("file"); err != nil {
		return verb.Work{}, err
	}
	into, err := args.String("into")
	if err != nil {
		return verb.Work{}, err
	}
	if l.into, err = itempath.CleanFolder("into", into); err != nil {
		return verb.Work{}, err
	}
	if l.declare, err = declareFrom(args); err != nil {
		return verb.Work{}, err
	}
	target := l.into
	if target == "" {
		target = "(notes from a file)"
	}
	if l.file == "" {
		if !args.Has("size") {
			return verb.Work{}, obs.E(obs.BadRequest, "argument file or size is required: size= gives an address to upload the file to", nil)
		}
		n, err := args.Int("size", 0)
		if err != nil {
			return verb.Work{}, err
		}
		size, err := upload.Size(n)
		if err != nil {
			return verb.Work{}, err
		}
		return verb.Work{Target: target, Outside: true, Run: func(ctx context.Context, tx *workspace.Tx) (answer.Answer, error) {
			return loadAddress(ctx, tx, files, l, size)
		}}, nil
	}
	if !blobs.IsUploadID(l.file) {
		return verb.Work{}, obs.E(obs.BadRequest, "argument file must be the id an upload address came with, such as u0123456789abcdef01234567", nil)
	}
	u := &upload.Spent{Files: files, ID: l.file}
	return verb.Work{Target: target, Mutates: true, After: u.After, Run: func(ctx context.Context, tx *workspace.Tx) (answer.Answer, error) {
		u.WS = tx.WorkspaceID
		a, err := runLoad(ctx, tx, files, l)
		u.Kept = a.Status != nil
		return a, err
	}}, nil
}

// call is the load call with this file, plus extra pairs.
func (l loadArgs) call(extra ...string) answer.Call {
	args := []string{"file", l.file}
	if l.into != "" {
		args = append(args, "into", l.into)
	}
	return answer.C("note", "load", append(args, extra...)...)
}

// again is the load as sent, for a Rule refusal to print with declare.
func (l loadArgs) again(tx *workspace.Tx) retry {
	pairs := []string{"file", l.file}
	if l.into != "" {
		pairs = append(pairs, "into", l.into)
	}
	return retry{op: "load", pairs: append(pairs, "request_id", againRequestID(tx))}
}

func (l loadArgs) begin() answer.Call {
	args := []string{"size", "<the file's size in bytes>"}
	if l.into != "" {
		args = append(args, "into", l.into)
	}
	return answer.C("note", "load", args...)
}

func loadAddress(ctx context.Context, tx *workspace.Tx, files blobs.Store, l loadArgs, size int64) (answer.Answer, error) {
	if l.into != "" {
		people, err := roster.Load(ctx, tx)
		if err != nil {
			return answer.Answer{}, err
		}
		// A load into a folder the caller cannot write would be refused
		// whole; say so before the bytes travel.
		if r, err := grantcheck.Allow(ctx, tx, people, grants.Write, grants.Folder(l.into)); err != nil || r != nil {
			return answer.Answer{Refusal: r}, err
		}
	}
	what := "notes"
	if l.into != "" {
		what = "notes for " + l.into
	}
	return upload.Address(ctx, files, tx.WorkspaceID, size, "application/x-ndjson", what, func(id string) answer.Call {
		l.file = id
		return l.call("request_id", newRequestID())
	})
}

// againRequestID is the request_id for a call an answer offers in place of
// the one sent: the caller's own when it sent one, since a refused call or
// a dry run uses none up, and a fresh one otherwise.
func againRequestID(tx *workspace.Tx) string {
	if tx.RequestID != "" {
		return tx.RequestID
	}
	return newRequestID()
}

// newRequestID is a fresh retry key for a call the answer offers.
func newRequestID() string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	return "rq_" + hex.EncodeToString(b)
}

// loadRequestIDRule is said when a load comes without a request_id.
const loadRequestIDRule = "A load carries a request_id you choose, new for each load and the same on a retry, so it never files twice."

func noRequestID(l loadArgs) answer.Answer {
	fix := l.call("request_id", newRequestID())
	return answer.Answer{Refusal: &answer.Refusal{Code: obs.BadRequest, Fix: &fix,
		Why: loadRequestIDRule + " Nothing was filed."}}
}

// folderList is "general/a/ 12 · general/b/ 30", sorted by folder.
func folderList(counts map[string]int, order []string) string {
	parts := folderParts(counts, order)
	if len(parts) > foldersOnLine {
		parts = append(parts[:foldersOnLine:foldersOnLine], itoa(len(order)-foldersOnLine)+" more folders, every folder listed below")
	}
	return strings.Join(parts, " · ")
}

// foldersOnLine is how many folders the checked: line names; the answer's
// body lists them all (up to foldersListed) when there are more.
const (
	foldersOnLine = 12
	foldersListed = 400
)

func folderParts(counts map[string]int, order []string) []string {
	parts := make([]string, 0, len(order))
	for _, f := range order {
		name := f
		if name == "" {
			name = "(top level)"
		}
		parts = append(parts, name+" "+itoa(counts[f]))
	}
	return parts
}

// folderBody lists every folder a load fills, one per line, when the
// checked: line could not name them all; "" otherwise.
func folderBody(counts map[string]int, order []string) string {
	if len(order) <= foldersOnLine {
		return ""
	}
	parts := folderParts(counts, order)
	extra := ""
	if len(parts) > foldersListed {
		extra = "\n  … and " + itoa(len(parts)-foldersListed) + " more"
		parts = parts[:foldersListed]
	}
	return "every folder, with its notes (" + itoa(len(order)) + "):\n  " + strings.Join(parts, "\n  ") + extra
}
