package sqlguard

import (
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/obs"

	"modernc.org/sqlite"
)

// authorize is the callback SQLite calls. It must not panic and must not
// touch the connection.
//
// SQLite also says on whose behalf it is acting: the name of a view, a
// trigger, or a WITH expression. That name is chosen by whoever wrote the
// statement, so it decides nothing here. Every read and write is judged by
// the table it actually touches. A view therefore gives no reach beyond the
// caller's Grants on the tables beneath it, and Veratheon's own tables stay
// closed whatever a statement calls its parts.
func (g *Guard) authorize(action sqlite.AuthorizerActionCode, arg1, arg2, database, inside string) sqlite.AuthorizerReturnCode {
	g.mu.Lock()
	defer g.mu.Unlock()
	if !g.active {
		return sqlite.AuthorizerOK
	}
	if g.unlimited {
		return g.deny(obs.Internal, "", "the service could not set its limits for this statement")
	}
	// Only the workspace itself. No temporary or attached database exists
	// for a bot, and none may be named. While altering a table SQLite puts
	// other things in this argument (a column's name) and tidies its own
	// temporary catalogue, so those cases are judged where they arise.
	if database != "" && database != "main" && action != sqlite.AuthAlterTable && !g.alteringCatalogue(action, arg1, database) {
		return g.notAllowed(database, "only the workspace's own tables can be used")
	}

	switch action {
	case sqlite.AuthSelect, sqlite.AuthRecursive:
		return sqlite.AuthorizerOK

	case sqlite.AuthRead:
		if schemaTable(arg1) {
			return g.readCatalogue(inside)
		}
		return g.read(arg1)

	case sqlite.AuthInsert, sqlite.AuthUpdate, sqlite.AuthDelete:
		return g.write(arg1)

	case sqlite.AuthCreateTable:
		if reserved(arg1) {
			return g.notAllowed(arg1, "names starting with v_, sqlite_ or pragma_ are reserved")
		}
		if !g.access.CanCreate(arg1) {
			return g.deny(obs.NoWriteGrant, arg1, "")
		}
		g.seen.change(CreateTable, arg1, "")
		return sqlite.AuthorizerOK

	case sqlite.AuthAlterTable:
		// arg1 is the database, arg2 the table.
		if arg1 != "main" {
			return g.notAllowed(arg1, "only the workspace's own tables can be used")
		}
		return g.manage(arg2, AlterTable, "")

	case sqlite.AuthDropTable:
		return g.manage(arg1, DropTable, "")

	case sqlite.AuthCreateIndex:
		// arg1 is the index, arg2 the table. An index belongs to its table,
		// so it is created under the table's area. SQLite names the indexes
		// it makes itself for UNIQUE and PRIMARY KEY sqlite_autoindex_…;
		// those are allowed, on the same check of the table.
		if reserved(arg1) && !strings.HasPrefix(strings.ToLower(arg1), "sqlite_autoindex_") {
			return g.notAllowed(arg1, "names starting with v_, sqlite_ or pragma_ are reserved")
		}
		if reserved(arg2) {
			return g.notAllowed(arg2, "this table is not reachable with SQL")
		}
		if !g.access.CanCreate(arg2) {
			return g.deny(obs.NoWriteGrant, arg2, "")
		}
		g.seen.change(CreateIndex, arg2, arg1)
		return sqlite.AuthorizerOK

	case sqlite.AuthDropIndex:
		return g.manage(arg2, DropIndex, arg1)

	case sqlite.AuthCreateView, sqlite.AuthDropView:
		if reserved(arg1) {
			return g.notAllowed(arg1, "names starting with v_, sqlite_ or pragma_ are reserved")
		}
		if !g.access.CanMakeViews() {
			return g.deny(obs.RankRequired, arg1, "views are made and removed by the librarian")
		}
		kind := CreateView
		if action == sqlite.AuthDropView {
			kind = DropView
		}
		g.seen.change(kind, "", arg1)
		return sqlite.AuthorizerOK

	case sqlite.AuthPragma:
		return g.pragma(arg1, arg2)

	case sqlite.AuthFunction:
		// arg2 is the function's name.
		if allowedFunctions[strings.ToLower(arg2)] {
			return sqlite.AuthorizerOK
		}
		// SQLite rewrites the catalogue with its own functions while it
		// alters a table. They are allowed only inside an alteration this
		// statement was already allowed to make.
		if alterFunctions[strings.ToLower(arg2)] && g.seen.altered() {
			return sqlite.AuthorizerOK
		}
		return g.notAllowed(arg2+"()", "this function is not available")

	case sqlite.AuthTransaction, sqlite.AuthSavepoint:
		return g.notAllowed(strings.ToLower(arg1), "transactions are controlled by Veratheon: send the statements together and they run as one")

	case sqlite.AuthAttach, sqlite.AuthDetach:
		return g.notAllowed("attach", "other databases cannot be attached")

	case sqlite.AuthCreateTrigger, sqlite.AuthDropTrigger,
		sqlite.AuthCreateTempTrigger, sqlite.AuthDropTempTrigger:
		return g.notAllowed(arg1, "triggers are not available")

	case sqlite.AuthReindex:
		// Reported while an index is built. REINDEX on its own is refused:
		// it rebuilds indexes on tables the caller may hold nothing on, and
		// no bot needs it.
		if g.seen.madeIndex(arg1) {
			return sqlite.AuthorizerOK
		}
		return g.notAllowed("reindex", "this kind of statement is not available")
	}
	// Analyze, and anything a newer SQLite adds.
	return g.notAllowed("", "this kind of statement is not available")
}

// readCatalogue judges a read of SQLite's catalogue, which names every table,
// Veratheon's and those of areas the caller holds nothing on. A bot's read
// is handed the catalogue it may see by the caller (record puts the
// tables it may read in place of the name) and closes the real one with
// CloseCatalogue; what is left are SQLite's own reads while it creates,
// alters or drops something the guard already allowed. A view or trigger
// never reads it: one over the catalogue would hand it to every reader.
func (g *Guard) readCatalogue(inside string) sqlite.AuthorizerReturnCode {
	if g.closed || inside != "" {
		return g.notAllowed("sqlite_master", CatalogueReason)
	}
	return sqlite.AuthorizerOK
}

// CatalogueReason is why the real catalogue was not read.
const CatalogueReason = "the catalogue shows only the tables you may read, and only in a select of its own; record op=tables lists them"

func (g *Guard) read(table string) sqlite.AuthorizerReturnCode {
	if g.ownHousekeeping(table) {
		return sqlite.AuthorizerOK
	}
	if name, ok := strings.CutPrefix(strings.ToLower(table), "pragma_"); ok {
		// A table-valued pragma, pragma_table_info('t'). Reading it is
		// allowed only for the pragmas that describe a shape; SQLite runs
		// the pragma itself when the statement runs, and reports it here as
		// a pragma with its argument, which pragma judges like PRAGMA t(x).
		if shapePragmas[name] {
			return sqlite.AuthorizerOK
		}
		return g.notAllowed("pragma "+name, unavailable(name))
	}
	if reserved(table) {
		return g.notAllowed(table, "this table is not reachable with SQL")
	}
	if builtIn(table) {
		return g.notAllowed(table, "this table is not reachable with SQL")
	}
	if g.real != nil && !g.real[strings.ToLower(table)] && !g.seen.created(table) {
		// Not a table or a view: a name the statement gave to one of its
		// own parts (a WITH expression SQLite kept whole). It holds only
		// what the statement read to build it, and each of those reads is
		// judged here in its own right.
		return sqlite.AuthorizerOK
	}
	if g.seen.created(table) {
		// SQLite reading the table it is creating, to build the indexes
		// behind UNIQUE and PRIMARY KEY.
		return sqlite.AuthorizerOK
	}
	if !g.access.CanRead(table) {
		return g.deny(obs.NoReadGrant, table, "")
	}
	g.seen.read(table)
	return sqlite.AuthorizerOK
}

func (g *Guard) write(table string) sqlite.AuthorizerReturnCode {
	if schemaTable(table) {
		// Reported for every create, alter and drop, which are checked in
		// their own right. A statement naming the catalogue directly is
		// refused by SQLite itself.
		return sqlite.AuthorizerOK
	}
	if g.ownHousekeeping(table) {
		return sqlite.AuthorizerOK
	}
	if reserved(table) {
		return g.notAllowed(table, "this table is not reachable with SQL")
	}
	if !g.access.CanWrite(table) {
		return g.deny(obs.NoWriteGrant, table, "")
	}
	g.seen.write(table)
	return sqlite.AuthorizerOK
}

// ownHousekeeping reports whether SQLite is tidying one of its own tables
// as part of a change of shape this statement was already allowed to make:
// the AUTOINCREMENT counter of a dropped or renamed table, or the temporary
// catalogue during an alteration.
func (g *Guard) ownHousekeeping(table string) bool {
	switch strings.ToLower(table) {
	case "sqlite_sequence":
		return g.seen.droppedAny() || g.seen.altered()
	case "sqlite_temp_master", "sqlite_temp_schema":
		return g.seen.altered()
	}
	return false
}

// alteringCatalogue reports whether an action outside the main database is
// SQLite updating its temporary catalogue during an allowed alteration.
func (g *Guard) alteringCatalogue(action sqlite.AuthorizerActionCode, table, database string) bool {
	if database != "temp" || !g.seen.altered() {
		return false
	}
	switch action {
	case sqlite.AuthRead, sqlite.AuthUpdate, sqlite.AuthSelect, sqlite.AuthFunction:
		t := strings.ToLower(table)
		return action != sqlite.AuthRead && action != sqlite.AuthUpdate || t == "sqlite_temp_master" || t == "sqlite_temp_schema"
	}
	return false
}

func (g *Guard) manage(table string, kind SchemaChangeKind, name string) sqlite.AuthorizerReturnCode {
	if reserved(table) || (name != "" && reserved(name)) {
		return g.notAllowed(table, "this table is not reachable with SQL")
	}
	if !g.access.CanManage(table) {
		return g.deny(obs.NoManageGrant, table, "")
	}
	g.seen.change(kind, table, name)
	return sqlite.AuthorizerOK
}

// shapePragmas are the pragmas a bot may use, each only on a table it can
// read: they describe a shape and change nothing.
var shapePragmas = map[string]bool{
	"table_info": true, "table_xinfo": true, "index_list": true, "foreign_key_list": true,
	"index_info": true, "index_xinfo": true,
}

// TableListReason is why a pragma that lists every table was refused: it
// would name Veratheon's own and those the caller holds nothing on.
const TableListReason = "this pragma lists every table in the file; record op=tables lists the ones you may read"

func unavailable(pragma string) string {
	if pragma == "table_list" {
		return TableListReason
	}
	return pragmaUnavailable
}

const pragmaUnavailable = "this pragma is not available; the ones that describe a table you can read are " +
	"table_info, table_xinfo, index_list, index_info, index_xinfo and foreign_key_list, as PRAGMA table_info(t) or pragma_table_info('t')"

// pragma allows a short list that only describes shapes, and only for
// tables the caller can read. arg is the pragma's argument: here always the
// name of a table or an index. It is reached by PRAGMA and by the
// table-valued pragma_… form alike.
func (g *Guard) pragma(name, arg string) sqlite.AuthorizerReturnCode {
	n := strings.ToLower(name)
	if !shapePragmas[n] {
		return g.notAllowed("pragma "+name, unavailable(n))
	}
	switch n {
	case "index_info", "index_xinfo":
		// An index tells the shape of its table, so it is read under the
		// table's Grant.
		table, known := g.indexTable[strings.ToLower(arg)]
		if arg == "" || reserved(arg) || !known || reserved(table) {
			return g.notAllowed("pragma "+name+"("+arg+")", "it names no index of a table you can reach with SQL")
		}
		if !g.access.CanRead(table) {
			return g.deny(obs.NoReadGrant, table, "")
		}
		return sqlite.AuthorizerOK
	}
	if arg == "" {
		return g.notAllowed("pragma "+name, "it needs the name of a table, as pragma_"+n+"('t')")
	}
	if reserved(arg) {
		return g.notAllowed("pragma "+name+"("+arg+")", "it describes a table SQL cannot reach")
	}
	if !g.access.CanRead(arg) {
		return g.deny(obs.NoReadGrant, arg, "")
	}
	return sqlite.AuthorizerOK
}
