package workspace

import (
	"context"
	"database/sql"
	"time"

	"github.com/rafritts/veratheon/internal/obs"
	"github.com/rafritts/veratheon/internal/store"
)

// Credential identifies who is calling the workspace: the single Tyrant
// agent (the zero value) or the human owner (Human: true).
type Credential struct {
	Human   bool
	HumanID string // optional override; defaults to store.HumanID when Human is true
}

// Caller is who is calling, as every op sees it.
type Caller struct {
	ID   string
	Name string
	Kind store.Kind
}

// Known reports whether the call has a caller.
func (c Caller) Known() bool { return c.ID != "" }

// resolve returns the caller in the file. Both tyrant and human are seeded
// by store.Seed; recorded is false only if a custom HumanID has not been
// written to v_principals yet.
func resolve(ctx context.Context, conn *sql.Conn, cred Credential, now time.Time) (c Caller, recorded bool, err error) {
	if cred.Human || cred.HumanID != "" {
		id := cred.HumanID
		if id == "" {
			id = store.HumanID
		}
		p, err := store.PrincipalByID(ctx, conn, id)
		if obs.CodeOf(err) == obs.NotFound {
			name := store.HumanName
			if id != store.HumanID {
				name = id
			}
			return Caller{ID: id, Name: name, Kind: store.KindHuman}, false, nil
		}
		if err != nil {
			return Caller{}, false, err
		}
		return Caller{ID: p.ID, Name: p.Name, Kind: p.Kind}, true, nil
	}
	p, err := store.PrincipalByID(ctx, conn, store.TyrantID)
	if obs.CodeOf(err) == obs.NotFound {
		return Caller{ID: store.TyrantID, Name: store.TyrantName, Kind: store.KindAgent}, false, nil
	}
	if err != nil {
		return Caller{}, false, err
	}
	return Caller{ID: p.ID, Name: p.Name, Kind: p.Kind}, true, nil
}
