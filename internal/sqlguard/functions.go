package sqlguard

// allowedFunctions is every SQL function a bot may call: SQLite's scalar,
// aggregate, window, date, maths and JSON built-ins. A function is added
// here only after checking that it cannot read or write outside the
// workspace file, load code, or change how the connection behaves. That
// rules out load_extension, readfile, writefile, edit, fts3_tokenizer, and
// the sqlite_* introspection functions other than sqlite_version.
var allowedFunctions = set(
	// scalar
	"abs", "char", "coalesce", "concat", "concat_ws", "format", "glob", "hex",
	"ifnull", "iif", "if", "instr", "length", "like", "likelihood", "likely",
	"lower", "ltrim", "max", "min", "nullif", "octet_length", "printf",
	"quote", "random", "randomblob", "replace", "round", "rtrim", "sign",
	"soundex", "substr", "substring", "trim", "typeof", "unhex", "unicode",
	"unlikely", "upper", "zeroblob", "changes", "last_insert_rowid",
	"total_changes", "sqlite_version", "unistr", "unistr_quote",
	// aggregate and window
	"avg", "count", "group_concat", "string_agg", "sum", "total", "median",
	"percentile", "percentile_cont", "percentile_disc",
	"row_number", "rank", "dense_rank", "percent_rank", "cume_dist", "ntile",
	"lag", "lead", "first_value", "last_value", "nth_value",
	// date and time
	"date", "time", "datetime", "julianday", "unixepoch", "strftime",
	"timediff", "current_date", "current_time", "current_timestamp",
	// maths
	"acos", "acosh", "asin", "asinh", "atan", "atan2", "atanh", "ceil",
	"ceiling", "cos", "cosh", "degrees", "exp", "floor", "ln", "log",
	"log10", "log2", "mod", "pi", "pow", "power", "radians", "sin", "sinh",
	"sqrt", "tan", "tanh", "trunc",
	// JSON
	"json", "jsonb", "json_array", "jsonb_array", "json_array_length",
	"json_error_position", "json_extract", "jsonb_extract", "json_insert",
	"jsonb_insert", "json_object", "jsonb_object", "json_patch",
	"jsonb_patch", "json_pretty", "json_remove", "jsonb_remove",
	"json_replace", "jsonb_replace", "json_set", "jsonb_set", "json_type",
	"json_valid", "json_quote", "json_group_array", "jsonb_group_array",
	"json_group_object", "jsonb_group_object", "->", "->>",
)

// alterFunctions are SQLite's own, used by ALTER TABLE to rewrite the
// catalogue. SQLite refuses them in ordinary SQL; the guard allows them only
// inside an alteration it has already allowed.
var alterFunctions = set(
	"sqlite_rename_table", "sqlite_rename_column", "sqlite_rename_test",
	"sqlite_rename_quotefix", "sqlite_drop_column", "sqlite_fail",
)

func set(names ...string) map[string]bool {
	m := make(map[string]bool, len(names))
	for _, n := range names {
		m[n] = true
	}
	return m
}
