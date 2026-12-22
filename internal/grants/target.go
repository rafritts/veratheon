// Package grants decides whether a principal may touch a thing, by rank,
// custody and the Grants in v_grants (VERATHEON_APP.md, "Custody, groups
// and Grants"). Grants only allow: there is no deny and no condition, so a
// decision is the highest level any source gives, compared with the level
// needed.
package grants

import (
	"strings"
)

// Level is how far a Grant reaches. Each includes the one before.
type Level int

const (
	None   Level = iota
	Read         // look at content
	Write        // add and edit content; create tables under an area's prefix
	Manage       // rename, remove, alter or drop
)

func (l Level) String() string {
	switch l {
	case Read:
		return "read"
	case Write:
		return "write"
	case Manage:
		return "manage"
	}
	return "none"
}

// ParseLevel reads a level as stored in v_grants.
func ParseLevel(s string) (Level, bool) {
	switch s {
	case "read":
		return Read, true
	case "write":
		return Write, true
	case "manage":
		return Manage, true
	}
	return None, false
}

// TargetKind is what a Target names.
type TargetKind int

const (
	KindItem   TargetKind = iota + 1 // a note or doc, by path
	KindFolder                       // a folder, ending in "/"
	KindTable                        // a bot-made table
	KindArea                         // an area: its folder and every table under its prefix
)

// Target is what a call is about.
type Target struct {
	Kind TargetKind
	Name string
}

// Item names a note or doc by its path.
func Item(path string) Target {
	return Target{KindItem, strings.TrimSuffix(strings.TrimPrefix(path, "/"), "/")}
}

// Folder names a folder; the trailing "/" is added if missing.
func Folder(path string) Target {
	path = strings.TrimPrefix(path, "/")
	if !strings.HasSuffix(path, "/") {
		path += "/"
	}
	return Target{KindFolder, path}
}

// Table names a table.
func Table(name string) Target { return Target{KindTable, name} }

// Area names an area.
func Area(name string) Target { return Target{KindArea, name} }

// Askable is the thing a Grant could be made on that would cover this
// target, in the words a refusal uses: "resumes/", "table leads",
// "area general". An item is covered by the folder it sits in.
func (t Target) Askable() string {
	switch t.Kind {
	case KindItem:
		if i := strings.LastIndex(t.Name, "/"); i >= 0 {
			return t.Name[:i+1]
		}
		return t.Name
	case KindTable:
		return "table " + t.Name
	case KindArea:
		return "area " + t.Name
	}
	return t.Name
}

// path is the folder-or-item path a target lives at, "" for tables and areas.
func (t Target) path() string {
	if t.Kind == KindItem || t.Kind == KindFolder {
		return t.Name
	}
	return ""
}

// under reports whether a path is in folder (a folder is in itself).
func under(path, folder string) bool {
	return folder != "" && strings.HasPrefix(path, folder)
}
