package grants

import (
	"context"
	"database/sql"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
)

// On is what a Grant is made on, as a bot writes it: a folder ending in
// "/", "table <name>", or "area <name>". A bare name is resolved against
// the file by Resolve: an area of that name, else a table.
type On struct {
	Kind string // folder, table, area; "" until a bare name is resolved
	Name string // a folder ends in "/"
}

// String is the form refusals, desk requests and calls use.
func (o On) String() string {
	switch o.Kind {
	case "table", "area":
		return o.Kind + " " + o.Name
	}
	return o.Name
}

// Target is the decision target the Grant covers.
func (o On) Target() Target {
	switch o.Kind {
	case "table":
		return Table(o.Name)
	case "area":
		return Area(o.Name)
	}
	return Folder(o.Name)
}

// onForms is how a place is written, with one example of each.
const onForms = `a folder ending in "/" such as finance/, "table <name>" such as table sales_leads, or "area <name>" such as area sales`

// ParseOn reads what a bot wrote in the argument named arg. It refuses
// library/, on which no Grant can be made. An error names arg, the
// argument the bot sent, and shows the accepted forms.
func ParseOn(arg, s string) (On, error) {
	s = strings.TrimSpace(s)
	bad := obs.Ef(obs.BadRequest, nil, "argument %s must be one place: %s", arg, onForms)
	var o On
	switch {
	case s == "":
		return On{}, bad
	case strings.HasPrefix(s, "table "):
		o = On{"table", strings.TrimSpace(s[len("table "):])}
	case strings.HasPrefix(s, "area "):
		o = On{"area", strings.TrimSpace(s[len("area "):])}
	case strings.Contains(s, "/"):
		f := strings.TrimPrefix(s, "/")
		if !strings.HasSuffix(f, "/") {
			f += "/"
		}
		o = On{"folder", f}
	default:
		o = On{"", s}
	}
	if o.Name == "" || o.Name == "/" || strings.ContainsAny(o.Name, " \t\n") {
		return On{}, bad
	}
	if o.Kind == "folder" && under(o.Name, libraryFolder) {
		return On{}, obs.E(obs.BadRequest, "no Grant can be made on library/: every bot reads it and only the Chief of Staff and the librarian write it", nil)
	}
	return o, nil
}

// Resolve settles a bare name: an area of that name, else a table. It
// returns obs.NotFound when the name is neither. A table or area named
// outright must exist; a folder need not.
func Resolve(ctx context.Context, conn *sql.Conn, o On) (On, error) {
	switch o.Kind {
	case "folder":
		return o, nil
	case "area":
		if _, err := store.AreaByName(ctx, conn, o.Name); err != nil {
			return On{}, err
		}
		return o, nil
	case "table":
		ok, err := store.TableExists(ctx, conn, o.Name)
		if err != nil {
			return On{}, err
		}
		if !ok {
			return On{}, obs.E(obs.NotFound, "no table by that name", nil)
		}
		return o, nil
	}
	if _, err := store.AreaByName(ctx, conn, o.Name); err == nil {
		return On{"area", o.Name}, nil
	} else if obs.CodeOf(err) != obs.NotFound {
		return On{}, err
	}
	ok, err := store.TableExists(ctx, conn, o.Name)
	if err != nil {
		return On{}, err
	}
	if ok {
		return On{"table", o.Name}, nil
	}
	return On{}, obs.E(obs.NotFound, "a bare name is neither an area nor a table", nil)
}

// FromGrant is what a stored Grant is on.
func FromGrant(g store.Grant) On { return On{g.OnKind, g.Target} }

// Want is a Grant asked for: a level on something.
type Want struct {
	Level Level
	On    On
}

func (w Want) String() string { return w.Level.String() + " on " + w.On.String() }

// ParseWant accepts {"level": …, "on": …} or the text "write on finance/",
// because bots send both.
//
// arg is the argument the bot sent (want, wants, grants); every error names
// it and shows a form that works. Anything past the place (who it is for,
// why) belongs in other arguments, and the error says so.
func ParseWant(arg string, it any) (Want, error) {
	bad := obs.Ef(obs.BadRequest, nil, `argument %s must be one Grant written as "<level> on <place>", such as "read on finance/", "write on table sales_leads" or "read on area sales"; the level is read, write or manage`, arg)
	var level, on string
	switch v := it.(type) {
	case map[string]any:
		level, _ = v["level"].(string)
		on, _ = v["on"].(string)
	case string:
		var ok bool
		level, on, ok = strings.Cut(strings.TrimSpace(v), " ")
		if !ok {
			return Want{}, bad
		}
		on = strings.TrimSpace(on)
		if r, cut := strings.CutPrefix(on, "on "); cut {
			on = r
		}
	default:
		return Want{}, bad
	}
	l, ok := ParseLevel(strings.ToLower(strings.TrimSpace(level)))
	if !ok {
		return Want{}, bad
	}
	o, err := ParseOn(arg, on)
	if err != nil {
		if place, rest, extra := strings.Cut(strings.TrimSpace(on), " "); extra && !strings.HasPrefix(on, "table ") && !strings.HasPrefix(on, "area ") {
			return Want{}, obs.Ef(obs.BadRequest, nil,
				`argument %s names only the Grant, "<level> on <place>", such as "%s on %s"; the words after the place (%d of them) belong in ask or why`,
				arg, l, place, len(strings.Fields(rest)))
		}
		return Want{}, err
	}
	return Want{Level: l, On: o}, nil
}

// OnQueues reports whether the Grant is on queues: a folder under queues/
// or the area queues. A level there means queue work, which the level's
// name alone did not tell a bot: a vetter read "write on queues/vetting/"
// and did not know it meant taking.
func (o On) OnQueues() bool {
	switch o.Kind {
	case "area":
		return o.Name == store.AreaQueues
	case "table":
		return false
	}
	return strings.HasPrefix(o.Name, store.FolderQueue)
}

// QueueWords is what a level on a queue lets a bot do, in queue words.
func QueueWords(l Level) string {
	switch l {
	case Read:
		return "see it and its items; add work unless a Rule limits who adds"
	case Write:
		return "take, finish, fail"
	case Manage:
		return "pause, requeue, drop"
	}
	return ""
}

// Described is a Grant as "<level> on <place>", with the queue words after
// it when the place is queues.
func Described(l Level, o On) string {
	s := l.String() + " on " + o.String()
	if o.OnQueues() {
		s += " (" + QueueWords(l) + ")"
	}
	return s
}
