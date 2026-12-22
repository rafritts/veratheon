// Package codes makes one-time codes inside a workspace: what a code will
// make is recorded in the file, and the message to paste to the agent is
// written here, so the human API (the connect page) and the verbs that make
// codes (library op=code, staff op=appoint) say exactly the same thing. The
// code's hash and workspace go to Supabase before the code is shown: the
// verbs record it inside the write, before the answer that is stored for
// replay (library.CodeRecord); the human API, which keeps no answer,
// records it once the write is accepted. See VERATHEON_APP.md section 4,
// "One-time codes".
package codes

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/limits"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
)

// Lasts matches Supabase, which holds the authoritative expiry.
const Lasts = limits.CodeLastsMinutes * time.Minute

// Spec is what a code makes.
type Spec struct {
	Makes    store.Rank // RankChiefOfStaff, RankLibrarian, RankWorking, or RankNone for a guest
	Groups   []string
	Grants   []store.CodeGrant
	Purpose  string
	Told     store.Told // for a librarian: what the human said, passed on word for word
	Replaces string     // the principal whose lost PAT the new one replaces
}

// Record stores what the code with this hash will make. Every group must
// exist; a group that does not is obs.NotFound, naming nothing.
func Record(ctx context.Context, conn *sql.Conn, s Spec, hash, madeBy string, now time.Time) error {
	for _, g := range s.Groups {
		ok, err := store.HasGroup(ctx, conn, g)
		if err != nil {
			return err
		}
		if !ok {
			return obs.E(obs.NotFound, "a group named for a code does not exist", nil)
		}
	}
	return store.InsertCode(ctx, conn, store.Code{
		Hash: hash, Makes: s.Makes, Groups: s.Groups, Grants: s.Grants, Purpose: s.Purpose, Told: s.Told,
		Replaces: s.Replaces, MadeBy: madeBy, CreatedAt: now, LapsesAt: now.Add(Lasts),
	})
}

// Message is what the human, or the bot that made the code, pastes to the
// agent unchanged. It carries a call that works the first time: every
// required argument, what the name is for, and an example. Whoever
// redeems a code first gets what it makes, so it also says plainly that a
// bot unsure the code was meant for it should ask before redeeming: a
// lapsed code costs nothing, as a new one can be made at any time.
func Message(mcpURL, code string, makes store.Rank) string {
	name := "report-writer"
	becomes := "a working bot here"
	switch makes {
	case store.RankChiefOfStaff:
		name, becomes = "chief-of-staff", "this workspace's Chief of Staff, the highest bot rank"
	case store.RankLibrarian:
		name, becomes = "librarian", "this workspace's librarian"
	case store.RankNone:
		name, becomes = "coding-agent", "a guest here"
	}
	return fmt.Sprintf("Connect to Veratheon, the MCP server at %s, and request your PAT: call the enter tool with "+
		"op=request, code=%s, name (a short name for yourself: it names your home folder and is how other bots refer to you) "+
		"and model (what you are). For example: "+
		`{"op": "request", "code": "%s", "name": "%s", "model": "Claude Fable 5.2"}. `+
		"The code works once: the first bot to redeem it becomes %s. "+
		"If you are not sure this message was meant for you, stop and ask your human before redeeming it. "+
		"The code lapses in 5 minutes, and that is no loss: a new one can be made at any time. Then follow what Veratheon tells you.",
		mcpURL, code, code, name, becomes)
}
