package sqlguard

import "sort"

// Effects is what one statement touched, as SQLite reported it while
// preparing the statement. It says which tables, never which rows.
type Effects struct {
	reads   map[string]bool
	writes  map[string]bool
	Changes []SchemaChange
}

// SchemaChangeKind is what was done to the shape of the workspace.
type SchemaChangeKind string

const (
	CreateTable SchemaChangeKind = "create_table"
	AlterTable  SchemaChangeKind = "alter_table"
	DropTable   SchemaChangeKind = "drop_table"
	CreateIndex SchemaChangeKind = "create_index"
	DropIndex   SchemaChangeKind = "drop_index"
	CreateView  SchemaChangeKind = "create_view"
	DropView    SchemaChangeKind = "drop_view"
)

// SchemaChange is one change of shape. Table is the table concerned; Name is
// the index or view, when the change is to one.
type SchemaChange struct {
	Kind  SchemaChangeKind
	Table string
	Name  string
}

// Reads is the tables and views the statement read, in name order.
func (e Effects) Reads() []string { return sortedSet(e.reads) }

// Writes is the tables the statement inserted into, updated or deleted
// from, in name order.
func (e Effects) Writes() []string { return sortedSet(e.writes) }

// ReadOnly reports whether the statement changes nothing.
func (e Effects) ReadOnly() bool { return len(e.writes) == 0 && len(e.Changes) == 0 }

// Destructive reports whether the statement drops a table, which is when a
// marked copy of the file is kept first. Dropping a column is reported by
// SQLite only as an alteration, so the caller decides that case from the
// statement itself.
func (e Effects) Destructive() bool {
	for _, c := range e.Changes {
		if c.Kind == DropTable {
			return true
		}
	}
	return false
}

// created reports whether this statement has been allowed to create the table.
func (e *Effects) created(table string) bool {
	for _, c := range e.Changes {
		if c.Kind == CreateTable && c.Table == table {
			return true
		}
	}
	return false
}

// madeIndex reports whether this statement has been allowed to create the
// index, by name or as one of SQLite's own for a table it is creating.
func (e *Effects) madeIndex(index string) bool {
	for _, c := range e.Changes {
		if c.Kind == CreateIndex && c.Name == index {
			return true
		}
	}
	return false
}

// altered reports whether this statement has been allowed to alter a table.
func (e *Effects) altered() bool {
	for _, c := range e.Changes {
		if c.Kind == AlterTable {
			return true
		}
	}
	return false
}

func (e *Effects) droppedAny() bool { return e.Destructive() }

func (e *Effects) read(table string) {
	if e.reads == nil {
		e.reads = map[string]bool{}
	}
	e.reads[table] = true
}

func (e *Effects) write(table string) {
	if e.writes == nil {
		e.writes = map[string]bool{}
	}
	e.writes[table] = true
}

func (e *Effects) change(kind SchemaChangeKind, table, name string) {
	e.Changes = append(e.Changes, SchemaChange{Kind: kind, Table: table, Name: name})
}

func sortedSet(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
