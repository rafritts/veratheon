// Package doc is the doc verb: formal products (a PDF, a docx, a report)
// whose bytes are a blob and whose text is extracted on filing. See
// VERATHEON_APP.md section 5, "Spending no tokens", "Docs and blob bytes",
// "Concurrent writers" and "History of data".
//
// A small doc is filed in one call with its bytes inline. A large one is
// uploaded straight to blob storage between begin and commit, so its bytes
// never travel through MCP arguments. Every change answers with the status
// block, whose checked: line says whether identical bytes are already filed
// elsewhere, what the Rules said, and whether the text could be extracted.
// A read gives the description and the text, a long text as its outline and
// a first part, never the pile.
package doc

import (
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/blobs"
	"github.com/rafritts/veratheon-tyrant/internal/limits"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
)

// MaxInline is the most bytes doc op=add and doc op=revise carry in the
// call. Larger files use begin and commit.
const MaxInline = limits.DocInlineBytes

// DefaultMaxBytes is the largest doc begin accepts when Config leaves it
// unset: the blob bucket's file size limit.
const DefaultMaxBytes = limits.UploadBytes

// How long the addresses the verb hands out work.
const (
	uploadLasts = limits.UploadAddressMinutes * time.Minute
	fetchLasts  = 5 * time.Minute
)

// Config is what the verb needs beyond the workspace.
type Config struct {
	Blobs    blobs.Store
	MaxBytes int64 // largest doc; DefaultMaxBytes when 0
}

// deps is Config as the ops share it.
type deps struct {
	blobs    blobs.Store
	maxBytes int64
}

// New makes the doc tool.
func New(cfg Config) verb.Verb {
	d := &deps{blobs: cfg.Blobs, maxBytes: cfg.MaxBytes}
	if d.maxBytes <= 0 {
		d.maxBytes = DefaultMaxBytes
	}
	return verb.Verb{
		Name:    "doc",
		Summary: "Docs: files such as PDFs, every version kept, read as text.",
		Ops: []verb.Op{addOp(d), beginOp(d), commitOp(d), readOp, statusOp, fetchOp(d), listOp, describeOp,
			reviseOp(d), removeOp, historyOp, restoreOp, undoOp},
	}
}
