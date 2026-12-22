package grants

import (
	"context"
	"database/sql"
	"strconv"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
)

// Who is the caller as a decision needs it.
type Who struct {
	ID     string
	Name   string
	Kind   store.Kind
	Rank   store.Rank
	Groups []string
}

// Decision is the outcome, with what a refusal or the log needs to say.
type Decision struct {
	Allowed bool
	// Override is set when rank allowed the call and nothing else would
	// have. The design asks for such calls to be logged as overrides.
	Override bool
	Held     Level  // the highest level the caller holds on the target
	Via      string // where Held comes from: "group cs-reps", "custody", "home folder", …
	// GrantID is the Grant Held comes from, 0 when it comes from rank,
	// custody, a home folder or the library.
	GrantID int64
	Missing string // for a refusal: "write on resumes/"
}

// Source is the deciding source of an allowed decision as the audit trail
// keeps it: "grant:12", "custody", "home folder", "guest tables",
// "library", or "rank" when rank alone allowed it.
func (d Decision) Source() string {
	switch {
	case d.Override:
		return "rank"
	case d.GrantID != 0:
		return "grant:" + strconv.FormatInt(d.GrantID, 10)
	}
	return d.Via
}

// libraryFolder is the reserved folder of Conventions. Every principal
// reads it; only the ranks that write Conventions write it; no Grant can be
// made on it.
const libraryFolder = "library/"

// Decide says whether who may act at level want on t, following the steps
// of "Custody, groups and Grants": rank, then custody, then every Grant
// that covers the target, highest level wins, and no Grant means refused.
func Decide(ctx context.Context, conn *sql.Conn, who Who, want Level, t Target) (Decision, error) {
	held, via, grantID, err := highest(ctx, conn, who, t)
	if err != nil {
		return Decision{}, err
	}
	d := Decision{Held: held, Via: via, GrantID: grantID}
	switch {
	case held >= want:
		d.Allowed = true
	case byRank(who.Rank):
		d.Allowed, d.Override = true, true
	default:
		d.Missing = want.String() + " on " + t.Askable()
	}
	return d, nil
}

// byRank is step 1: the human, the Chief of Staff and the librarian are
// always allowed.
func byRank(r store.Rank) bool {
	return r == store.RankHuman || r == store.RankChiefOfStaff || r == store.RankLibrarian
}

func highest(ctx context.Context, conn *sql.Conn, who Who, t Target) (Level, string, int64, error) {
	if p := t.path(); under(p, libraryFolder) || p == strings.TrimSuffix(libraryFolder, "/") {
		if byRank(who.Rank) {
			return Manage, "rank", 0, nil
		}
		return Read, "library", 0, nil
	}

	best, via, grantID := None, "", int64(0)
	take := func(l Level, from string, id int64) {
		if l > best {
			best, via, grantID = l, from, id
		}
	}

	// A principal is custodian of its own home folder, so it always has
	// manage there (it may move and remove its own notes); a guest has
	// write in its own tables (section 4, Principals).
	if home := homeFolder(who); home != "" && under(t.path(), home) {
		take(Manage, "home folder", 0)
	}
	if who.Kind == store.KindGuest && t.Kind == KindTable && strings.HasPrefix(t.Name, guestTablePrefix(who)) {
		take(Write, "guest tables", 0)
	}

	// Step 2: the custodian has manage.
	isCustodian, err := custodian(ctx, conn, who, t)
	if err != nil {
		return None, "", 0, err
	}
	if isCustodian {
		take(Manage, "custody", 0)
	}

	// Step 3: every Grant to the caller or its groups that covers t.
	if who.ID != "" {
		list, err := store.GrantsFor(ctx, conn, who.ID, who.Groups)
		if err != nil {
			return None, "", 0, err
		}
		var areas map[string]store.Area
		for _, g := range list {
			level, ok := ParseLevel(g.Level)
			if !ok || level <= best {
				continue
			}
			if g.OnKind == "area" && areas == nil {
				if areas, err = areaIndex(ctx, conn); err != nil {
					return None, "", 0, err
				}
			}
			if covers(g, t, areas) {
				take(level, source(g), g.ID)
			}
		}
	}
	return best, via, grantID, nil
}

func homeFolder(who Who) string {
	switch who.Kind {
	case store.KindBot:
		return "home/" + who.Name + "/"
	case store.KindGuest:
		return "guests/" + who.Name + "/"
	}
	return ""
}

func guestTablePrefix(who Who) string { return "guest_" + who.Name + "_" }

func custodian(ctx context.Context, conn *sql.Conn, who Who, t Target) (bool, error) {
	if who.ID == "" {
		return false, nil
	}
	var c store.Custody
	var found bool
	var err error
	switch t.Kind {
	case KindItem, KindFolder:
		c, found, err = store.CustodyOfPath(ctx, conn, t.Name)
	case KindTable:
		c, found, err = store.CustodyOfTable(ctx, conn, t.Name)
	case KindArea:
		a, aerr := store.AreaByName(ctx, conn, t.Name)
		if aerr != nil {
			// An area that does not exist has no custodian; the op that
			// named it reports that it does not exist.
			return false, ignoreNotFound(aerr)
		}
		c, found, err = store.CustodyOfPath(ctx, conn, a.Folder)
	}
	return found && c.Custodian == who.ID, err
}

// covers reports whether a Grant reaches t. A folder Grant covers
// everything under the folder; an area Grant covers the area's folder and
// every table under its prefix, and the area itself.
func covers(g store.Grant, t Target, areas map[string]store.Area) bool {
	switch g.OnKind {
	case "folder":
		return under(t.path(), g.Target)
	case "table":
		return t.Kind == KindTable && t.Name == g.Target
	case "area":
		a, ok := areas[g.Target]
		if !ok || a.Archived {
			return false
		}
		switch t.Kind {
		case KindArea:
			return t.Name == a.Name
		case KindTable:
			return a.TablePrefix != "" && strings.HasPrefix(t.Name, a.TablePrefix)
		default:
			return under(t.path(), a.Folder)
		}
	}
	return false
}

// Covers is covers for a caller that decides many targets at once, such as
// watch working out which calls a Grant was used for. areas is every area
// by name.
func Covers(g store.Grant, t Target, areas map[string]store.Area) bool { return covers(g, t, areas) }

func source(g store.Grant) string {
	if g.Group != "" {
		return "group " + g.Group
	}
	return "a Grant to you by name"
}

func areaIndex(ctx context.Context, conn *sql.Conn) (map[string]store.Area, error) {
	list, err := store.Areas(ctx, conn)
	if err != nil {
		return nil, err
	}
	m := make(map[string]store.Area, len(list))
	for _, a := range list {
		m[a.Name] = a
	}
	return m, nil
}

func ignoreNotFound(err error) error {
	if obs.CodeOf(err) == obs.NotFound {
		return nil
	}
	return err
}
