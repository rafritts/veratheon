// Package mcp holds the registry: the verbs the service exposes, in the
// order the tool list shows them. A verb exists for bots when, and only
// when, it is in Verbs.
package mcp

import (
	"github.com/rafritts/veratheon-tyrant/internal/identity"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/batch"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/comment"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/desk"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/doc"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/enter"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/find"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/issue"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/library"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/look"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/note"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/queue"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/record"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/source"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/staff"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/watch"
)

// Verbs returns every workspace verb. enter is built here because it issues PATs and
// points new bots at the others; library and staff make one-time codes, so
// they are given what that needs; record derives its confirmation codes'
// key from the signer. batch runs steps of every other verb;
// doc stores bytes in docs.Blobs, where record and note read their uploads.
func Verbs(signer *identity.PATSigner, codes library.Config, docs doc.Config) []verb.Verb {
	rec := record.NewWithFiles(signer, docs.Blobs)
	dv := doc.New(docs)
	nv := note.New(docs.Blobs)
	others := []verb.Verb{
		look.Verb,
		find.Verb,
		nv,
		dv,
		source.Verb,
		rec,
		desk.Verb,
		comment.Verb,
		issue.Verb,
		queue.Verb,
		library.New(codes),
		staff.New(codes),
	}
	others = append(others, watch.New(others))
	names := []string{look.Verb.Name, nv.Name, dv.Name, desk.Verb.Name, rec.Name}
	all := append([]verb.Verb{enter.New(signer, names)}, others...)
	return append(all, batch.New(all))
}
