package workspace

import (
	"context"
	"database/sql"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/identity"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
)

// Credential is what the door extracted from the call. Exactly one is set.
type Credential struct {
	PAT       *identity.PAT // already passed the arithmetic check; Hash must be found in v_credentials
	HumanID   string        // a Supabase user id already verified by the door
	Redeeming bool          // enter op=request with a one-time code already consumed in Supabase; no caller exists yet
	// Developer is a developer credential, already checked by the door: a
	// maintainer of Veratheon looking inside the workspace. It reads only,
	// as DeveloperCaller, and leaves nothing in the file.
	Developer bool
	// Support is the checkout id of a support token the door has already
	// checked: its mac, its lapse time, that it names this workspace and
	// that it was not checked in. Its changes are made as veratheon-support.
	Support string
	// Service is the service itself, writing its support records into
	// Veratheon's own workspace as veratheon-service. Only the service sets
	// it; no door does.
	Service bool
	// Visitor is anyone on the internet reading a public workspace through
	// the website, signed in or not, whom the human API has already checked
	// the workspace is public for. It reads only, as VisitorCaller, leaves
	// nothing in the file, and is served only while the file's own copy of
	// the visibility says public too (read.go).
	Visitor bool
}

// staffKind is the kind of Veratheon's own principal the credential acts
// as, "" for any other caller.
func (c Credential) staffKind() store.Kind {
	switch {
	case c.Support != "":
		return store.KindSupport
	case c.Service:
		return store.KindService
	}
	return ""
}

// Traceless reports a caller whose reads leave nothing in the file: no read
// log row, no principal recorded. Its trail is the call line and the
// operational event. Its changes, when it may make any, are logged as
// anyone's are.
//
// A visitor is traceless too: the trail is the team's own record of its
// work, and anonymous reads of a public workspace are not part of it.
func (c Credential) Traceless() bool { return c.Developer || c.Visitor || c.staffKind() != "" }

// DeveloperCaller is who the developer reads as: ranked like the human, so
// every read is allowed, under a name of its own. It is never a principal
// of any file and never written to one.
var DeveloperCaller = Caller{ID: "developer", Name: "developer", Kind: store.KindHuman, Rank: store.RankHuman}

// VisitorCaller is who a visitor reads as: no rank, no groups, no Grants,
// never a principal of any file. The human API's routes a visitor may call
// read the file directly, above Grants, so rank does not decide what a
// visitor sees: the route allowlist does (internal/api/visitor.go).
var VisitorCaller = Caller{ID: "visitor", Name: "visitor", Kind: store.KindVisitor, Rank: store.RankNone}

// Caller is who is calling, as every op sees it.
type Caller struct {
	ID     string // "" only while redeeming, before the op has made the principal
	Name   string
	Kind   store.Kind
	Rank   store.Rank
	Groups []string // including everyone, for a team bot
}

// Known reports whether the call has a caller. It has none while an agent
// is redeeming a one-time code.
func (c Caller) Known() bool { return c.ID != "" }

// HomeFolder is where a principal's work lands when it gives no path; ""
// for the human, who has none.
func (c Caller) HomeFolder() string {
	switch c.Kind {
	case store.KindBot:
		return "home/" + c.Name + "/"
	case store.KindGuest:
		return "guests/" + c.Name + "/"
	}
	return ""
}

// resolve finds the caller in the file. recorded is false for a human the
// file has not seen yet: they proceed as themselves, and on the write path
// the caller records them.
func resolve(ctx context.Context, conn *sql.Conn, workspaceID string, cred Credential, now time.Time) (c Caller, recorded bool, err error) {
	switch {
	case cred.Redeeming:
		return Caller{}, true, nil
	case cred.Developer:
		return DeveloperCaller, true, nil
	case cred.Visitor:
		return VisitorCaller, true, nil
	case cred.staffKind() != "":
		// Not recorded until its first change; the write path records it.
		id := store.SupportName
		if cred.Service {
			id = store.ServiceName
		}
		p, err := store.PrincipalByID(ctx, conn, id)
		if obs.CodeOf(err) == obs.NotFound {
			return Caller{ID: id, Name: id, Kind: cred.staffKind(), Rank: store.RankHuman}, false, nil
		}
		if err != nil {
			return Caller{}, false, err
		}
		if p.Kind != cred.staffKind() {
			return Caller{}, false, obs.E(obs.Internal, "a staff id names another kind in this file", nil)
		}
		return Caller{ID: p.ID, Name: p.Name, Kind: p.Kind, Rank: p.Rank}, true, nil
	case cred.HumanID != "":
		p, err := store.PrincipalByID(ctx, conn, cred.HumanID)
		if obs.CodeOf(err) == obs.NotFound {
			return Caller{ID: cred.HumanID, Name: "human", Kind: store.KindHuman, Rank: store.RankHuman}, false, nil
		}
		if err != nil {
			return Caller{}, false, err
		}
		if p.Kind != store.KindHuman {
			return Caller{}, false, obs.E(obs.BadCredential, "a human id names a bot in this file", nil)
		}
		return Caller{ID: p.ID, Name: p.Name, Kind: p.Kind, Rank: p.Rank}, true, nil
	case cred.PAT != nil:
		if cred.PAT.WorkspaceID != workspaceID {
			return Caller{}, false, obs.E(obs.BadCredential, "PAT is for another workspace", nil)
		}
		cr, err := store.CredentialByHash(ctx, conn, cred.PAT.Hash)
		if obs.CodeOf(err) == obs.NotFound {
			return Caller{}, false, obs.E(obs.BadCredential, "PAT not known to this workspace", nil)
		}
		if err != nil {
			return Caller{}, false, err
		}
		if cr.Replaced {
			return Caller{}, false, obs.E(obs.BadCredential, "PAT was replaced by a newer one", nil)
		}
		p, err := store.PrincipalByID(ctx, conn, cr.PrincipalID)
		if err != nil {
			return Caller{}, false, err
		}
		// A guest whose PAT lapses is treated as evicted (section 4).
		if p.Evicted || cr.Lapsed(now) {
			return Caller{}, false, obs.E(obs.Evicted, "PAT holder evicted or PAT lapsed", nil)
		}
		c, err := callerOf(ctx, conn, p)
		return c, true, err
	}
	return Caller{}, false, obs.E(obs.NoCredential, "call carried no credential", nil)
}

func callerOf(ctx context.Context, conn *sql.Conn, p store.Principal) (Caller, error) {
	groups, err := store.GroupsOf(ctx, conn, p)
	if err != nil {
		return Caller{}, err
	}
	return Caller{ID: p.ID, Name: p.Name, Kind: p.Kind, Rank: p.Rank, Groups: groups}, nil
}

// isCredentialRefusal reports whether resolving failed because of who the
// caller is, which is an answer, rather than because the file could not be
// read, which is a failure.
func isCredentialRefusal(err error) bool {
	switch obs.CodeOf(err) {
	case obs.BadCredential, obs.Evicted, obs.NoCredential:
		return true
	}
	return false
}
