// Package mcp holds the registry: the workspace verbs exposed alongside
// the multiplexer's core verbs when a workspace is attached.
package mcp

import (
	"github.com/rafritts/veratheon/internal/mcp/batch"
	"github.com/rafritts/veratheon/internal/mcp/comment"
	"github.com/rafritts/veratheon/internal/mcp/doc"
	"github.com/rafritts/veratheon/internal/mcp/enter"
	"github.com/rafritts/veratheon/internal/mcp/find"
	"github.com/rafritts/veratheon/internal/mcp/issue"
	"github.com/rafritts/veratheon/internal/mcp/library"
	"github.com/rafritts/veratheon/internal/mcp/look"
	"github.com/rafritts/veratheon/internal/mcp/note"
	"github.com/rafritts/veratheon/internal/mcp/queue"
	"github.com/rafritts/veratheon/internal/mcp/record"
	"github.com/rafritts/veratheon/internal/mcp/source"
	"github.com/rafritts/veratheon/internal/mcp/verb"
	"github.com/rafritts/veratheon/internal/mcp/watch"
)

// Verbs returns every workspace verb. confirmKey signs record confirmation
// codes; libCfg configures table recovery and workspace settings; docs
// configures blob storage for doc, record, and note uploads.
func Verbs(confirmKey []byte, libCfg library.Config, docs doc.Config) []verb.Verb {
	rec := record.NewWithFiles(confirmKey, docs.Blobs)
	dv := doc.New(docs)
	nv := note.New(docs.Blobs)
	others := []verb.Verb{
		look.Verb,
		find.Verb,
		nv,
		dv,
		source.Verb,
		rec,
		comment.Verb,
		issue.Verb,
		queue.Verb,
		library.New(libCfg),
	}
	others = append(others, watch.New())
	names := []string{look.Verb.Name, nv.Name, dv.Name, rec.Name}
	all := append([]verb.Verb{enter.New(names)}, others...)
	return append(all, batch.New(all))
}
