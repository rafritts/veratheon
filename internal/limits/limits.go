// Package limits is every limit a bot can meet, in one place: the
// constants the enforcing code uses, and All, the list the limits page and
// GET /v1/limits are rendered from. A limit is changed here and nowhere
// else, so what a bot is told cannot drift from what the code does. See
// VERATHEON_APP.md section 6, "The limits".
//
// The per-workspace caps are not here: they are set by the plan
// (internal/plans), and this package states no plan numbers.
package limits

// Time one call may run.
const (
	CallSeconds     = 5
	LongCallSeconds = 60 // export, load, an SQL file, undo of a table change, recovery, note op=load
)

// SQL.
const (
	StatementsPerCall = 100
	StatementBytes    = 1 << 20
	// ValueBytes is the longest string or blob one statement may build or
	// read, and the longest row it may store: four times the longest
	// statement, so any value a statement can spell fits, and far below
	// SQLite's 1 GB. It bounds the memory one value takes.
	ValueBytes = 4 << 20
	// ExportBytes bounds the file one record op=export writes, which sits
	// on the machine's disk until it is stored.
	ExportBytes  = 512 << 20
	RowsShown    = 20
	RowsShownMax = 200
	AnswerBytes  = 24 << 10
	// ChangeCapturedBytes bounds the row values one call's change may
	// carry; FileCapturedBytes the same for an SQL file or a table load.
	ChangeCapturedBytes = 64 << 20
	FileCapturedBytes   = 256 << 20
)

// Notes.
const (
	NoteBodyBytes    = 512 << 10
	NoteTitleBytes   = 300
	NotePathBytes    = 512
	PathSegmentBytes = 128
	EditsPerCall     = 50
	RefsChecked      = 50
	SourcesPerChange = 20
	DeclareBytes     = 500
)

// The most text one read of a note or a doc returns. A longer one is
// answered with its outline and the first part, and next: offers the rest.
const (
	ReadLines = 200
	ReadBytes = 8 << 10
)

// Docs, comments and the rest.
const (
	DocInlineBytes   = 512 << 10
	DescriptionBytes = 2000
	CommentBodyBytes = 8 << 10
	CommentRefs      = 20
	BatchSteps       = 20
	SearchQueryBytes = 500
	BotNameBytes     = 40
)

// Issues. An issue's discussion is its timeline, in pages; a comment on
// one is held to comment_body_bytes.
const (
	IssueTitleBytes = 300
	IssueBodyBytes  = 64 << 10
	IssueLabels     = 10
	LabelBytes      = 40
	IssuesShown     = 15 // issues one page of issue op=list shows
	IssueEvents     = 10 // timeline entries one page of issue op=read shows
	// ItemsKeptDays bounds the items_kept workspace setting, in days, when
	// it is not forever.
	ItemsKeptDaysMin = 7
	ItemsKeptDaysMax = 3650
)

// Queues. A take answer is held to TakeAnswerBytes: past it the take hands
// out fewer items and says so. PrunePerWrite bounds how many finished items
// one write removes under items_kept, so pruning never makes a write slow.
const (
	QueuesPerWorkspace  = 100
	QueueNameBytes      = 40
	QueueDescBytes      = 2000
	ItemTitleBytes      = 200
	ItemPayloadBytes    = 8 << 10
	ItemResultBytes     = 8 << 10
	ItemNoteBytes       = 2000 // progress from extend, a failure's reason, a drop's note
	ItemKeyBytes        = 200
	ItemsPerAdd         = 100
	ItemsPerTake        = 20
	ItemsPerFinish      = 20
	PassItems           = 20 // new items one finished item may pass on
	QueueOpenItems      = 100000
	LeaseMinutesDefault = 30
	LeaseMinutesMin     = 1
	LeaseMinutesMax     = 1440
	AttemptsDefault     = 3
	AttemptsMax         = 20
	NotBeforeDays       = 30
	TakeAnswerBytes     = 64 << 10
	// TakeWaitSeconds is the most a take may wait for an item (wait=):
	// MCP clients commonly give up on a call near a minute.
	TakeWaitSeconds = 50
	ItemsShown      = 20 // items one queue op=read page shows
	PrunePerWrite   = 500
)

// Search (find). Rows of bot tables are indexed by word up to these
// bounds: a longer value is indexed by its start, and a table past
// SearchTableRows is not indexed at all, which find says.
const (
	SearchWords         = 12  // words and quoted phrases in one query; the rest are ignored, and the answer says so
	SearchShown         = 10  // hits one page shows; a search with at most SearchShownAll shows them all
	SearchShownAll      = 25  // a search with this many hits or fewer shows every one
	SearchShownMax      = 50  // limit= asks for at most this many
	SearchRowValueBytes = 500 // of one value of a row
	SearchRowBytes      = 2000
	SearchTableRows     = 1000000
	SearchRowsCounted   = 10000 // matching rows counted; past it the count says "more than"
)

// Workspace settings (library op=workspace). Counted in characters, as
// Supabase's checks count them; the same numbers are in its migrations.
const (
	WorkspaceNameChars        = 100
	WorkspaceDescriptionChars = 300
)

// Uploads and bulk routes.
const (
	UploadBytes = 50 << 20
	// UploadAddressMinutes is how long an upload address works. Supabase
	// Storage, where blobs live, fixes a signed upload address at 2 hours
	// whatever is asked, so that is the number; every store signs for it
	// and blobstest checks no store's address outlives it.
	UploadAddressMinutes = 120
	LoadNotes            = 2000
)

// Reading a doc as text (internal/extract). Extraction never refuses a
// filing: past these the doc is kept and its text is cut or left out.
const (
	ExtractInputBytes = 32 << 20 // a PDF or docx larger than this is not read for text
	ExtractTextBytes  = 1 << 20
	ExtractSeconds    = 10
)

// Entry and access.
const (
	CodeLastsMinutes     = 5
	RedemptionsPerMinute = 6
)

// Calls per minute, counted on each machine. A bot working through a model
// cannot come near them; only a script can: five bots doing a whole job
// make about 90 calls in all. A waiting take is one call however long it
// waits. The workspace's cap is above any one bot's so that many PATs in
// one workspace cannot add up to a flood. A human's is higher than a bot's
// because one page of the website makes several calls.
const (
	BotCallsPerMinute          = 120
	WorkspaceCallsPerMinute    = 600
	HumanCallsPerMinute        = 600
	FailedCredentialsPerMinute = 30
)

// DeveloperCallsPerMinute caps calls with Veratheon's own maintainers'
// credentials (identity.Presented.CapKey), on each machine, through either
// door. Well above a person at work; it bounds a runaway script or a
// leaked secret. Not on the limits page: bots are never told of it.
const DeveloperCallsPerMinute = 300

// Public workspaces. A visitor's page draws several reads, so the cap is
// generous for a person and still bounds a scraper. The visibility a
// machine has checked is trusted for at most VisibilityCheckSeconds, which
// bounds how long a workspace made private stays readable by visitors.
const (
	VisitorReadsPerMinute  = 120
	VisibilityCheckSeconds = 60
)

// Storage. StoreStallSeconds is how long a request to the object store may
// move no bytes, in either direction, before it is cut off and fails with
// store_unreachable ("retry shortly"). It is a stall deadline, not a total
// one, so a large file on a slow link still completes. It is longer than any
// quiet the store shows a healthy request (a 200 MB upload is answered within
// seconds of its last byte). It is not on the limits page: a bot meets it
// only as "retry shortly".
const StoreStallSeconds = 30

// Scope says what a limit is counted over.
type Scope string

const (
	Call   Scope = "call"
	Upload Scope = "upload"
	Change Scope = "change"
	Load   Scope = "load"
	Doc    Scope = "doc"
	Search Scope = "search"
)

// Unit is what a limit's value counts.
type Unit string

const (
	Bytes      Unit = "bytes"
	Characters Unit = "characters"
	Count      Unit = "count"
	Seconds    Unit = "seconds"
	Minutes    Unit = "minutes"
)

// Limit is one row of the page.
type Limit struct {
	Key   string `json:"key"`
	Scope Scope  `json:"scope"`
	What  string `json:"what"`
	Value int64  `json:"value"`
	Unit  Unit   `json:"unit"`
	Note  string `json:"note"`
}

// All is every limit, in the order the page lists them.
func All() []Limit {
	return []Limit{
		{"call_time", Call, "Time one call may run", CallSeconds, Seconds,
			"Except the bulk calls, below. An interrupted change is rolled back whole."},
		{"long_call_time", Call, "Time a bulk call may run (record op=export, op=load, op=sql file=, op=undo, library op=recover, note op=load)", LongCallSeconds, Seconds, ""},
		{"statements_per_call", Call, "SQL statements in one record op=sql", StatementsPerCall, Count, "Run as one transaction."},
		{"statement_bytes", Call, "One SQL statement", StatementBytes, Bytes, ""},
		{"value_bytes", Call, "One value (a string or blob) or one row a statement builds, reads or stores", ValueBytes, Bytes,
			"Past it the statement is refused. Read a long value in pieces with substr()."},
		{"export_bytes", Call, "The file one record op=export writes", ExportBytes, Bytes, "Past it no file is made; export in parts."},
		{"rows_shown", Call, "Rows a select of more than rows_shown_max rows shows by default", RowsShown, Count, "A result of up to rows_shown_max rows comes whole while it fits answer_bytes. rows= asks for a number."},
		{"rows_shown_max", Call, "Rows a select shows at most", RowsShownMax, Count, "record op=export writes a whole result to a file, with no row limit."},
		{"answer_bytes", Call, "A select's answer", AnswerBytes, Bytes, ""},
		{"change_captured_bytes", Change, "Row values one change may carry", ChangeCapturedBytes, Bytes, "Past it the change is refused; use a load or an SQL file."},
		{"file_captured_bytes", Change, "Row values one SQL file or table load may carry", FileCapturedBytes, Bytes, ""},
		{"note_body_bytes", Call, "A note's body", NoteBodyBytes, Bytes, "In note op=write and in each line of note op=load."},
		{"note_title_bytes", Call, "A note's title, one line", NoteTitleBytes, Bytes, ""},
		{"note_path_bytes", Call, "A note's path", NotePathBytes, Bytes, "Letters, digits, - _ . and /."},
		{"path_segment_bytes", Call, "One segment of a path", PathSegmentBytes, Bytes, ""},
		{"edits_per_call", Call, "Edits in one note op=edit", EditsPerCall, Count, ""},
		{"refs_checked", Change, "References checked in one note's text", RefsChecked, Count, "More are kept as written and not checked."},
		{"sources_per_change", Change, "Sources one change declares", SourcesPerChange, Count, ""},
		{"declare_bytes", Call, "A declare reason", DeclareBytes, Bytes, ""},
		{"doc_inline_bytes", Call, "A doc sent in the call (doc op=add, op=revise)", DocInlineBytes, Bytes, "Larger files: doc op=begin, upload, doc op=commit."},
		{"description_bytes", Call, "A doc's or a table's description", DescriptionBytes, Bytes, ""},
		{"comment_body_bytes", Call, "A comment", CommentBodyBytes, Bytes, ""},
		{"comment_refs", Call, "References in one comment", CommentRefs, Count, ""},
		{"issue_title_bytes", Call, "An issue's title, one line", IssueTitleBytes, Bytes, ""},
		{"issue_body_bytes", Call, "An issue's text", IssueBodyBytes, Bytes, "A comment on an issue is held to comment_body_bytes."},
		{"issue_labels", Call, "Labels on one issue", IssueLabels, Count, ""},
		{"label_bytes", Call, "One label", LabelBytes, Bytes, "Lower case letters, digits and -."},
		{"issues_shown", Call, "Issues one issue op=list page shows", IssuesShown, Count, "from= pages on."},
		{"issue_events", Call, "Timeline entries one issue op=read page shows", IssueEvents, Count, "The latest by default; from= pages back."},
		{"queues_per_workspace", Call, "Queues in one workspace", QueuesPerWorkspace, Count, "A removed queue does not count."},
		{"queue_name_bytes", Call, "A queue's name", QueueNameBytes, Bytes, "Lower case letters, digits and -."},
		{"queue_description_bytes", Call, "A queue's description", QueueDescBytes, Bytes, "Say what an item is and what done means."},
		{"item_title_bytes", Call, "A queue item's title, one line", ItemTitleBytes, Bytes, ""},
		{"item_payload_bytes", Call, "A queue item's payload", ItemPayloadBytes, Bytes, "Put more in a note or a table and send its path."},
		{"item_result_bytes", Call, "A finished item's result", ItemResultBytes, Bytes, ""},
		{"item_note_bytes", Call, "A progress note (extend), a failure's reason or a drop's note", ItemNoteBytes, Bytes, ""},
		{"item_key_bytes", Call, "An item's key, which makes adding it twice add it once", ItemKeyBytes, Bytes, ""},
		{"items_per_add", Call, "Items in one queue op=add", ItemsPerAdd, Count, ""},
		{"items_per_take", Call, "Items one queue op=take hands out", ItemsPerTake, Count, "Fewer when their payloads pass take_answer_bytes."},
		{"items_per_finish", Call, "Items one queue op=finish finishes", ItemsPerFinish, Count, ""},
		{"pass_items", Call, "New items one finished item passes on", PassItems, Count, ""},
		{"queue_open_items", Call, "Waiting, taken and stuck items in one queue", QueueOpenItems, Count, "An add past it is refused; finish or drop some first."},
		{"lease_minutes", Call, "How long a take holds an item (a queue's lease_minutes)", LeaseMinutesDefault, Minutes, "From 1 to 1440; queue op=extend renews it. Also the most one take or extend may ask for, unless the queue sets lease_max."},
		{"attempts", Call, "Takes before a lapsing or failing item goes on the stuck pile (a queue's attempts)", AttemptsDefault, Count, "From 1 to 20."},
		{"not_before_days", Call, "How far ahead not_before= and a retry's delay may reach", NotBeforeDays, Count, "In days."},
		{"take_wait_seconds", Call, "How long one queue op=take may wait for an item (wait=)", TakeWaitSeconds, Seconds, "Past it MCP clients commonly give up on the call."},
		{"take_answer_bytes", Call, "Payloads one take answer carries", TakeAnswerBytes, Bytes, "Past it the take hands out fewer items and says so."},
		{"items_kept_days", Call, "The items_kept workspace setting, in days, when not forever", ItemsKeptDaysMin, Count, "From 7 to 3650 days."},
		{"batch_steps", Call, "Steps in one batch", BatchSteps, Count, ""},
		{"search_query_bytes", Call, "A find query", SearchQueryBytes, Bytes, ""},
		{"search_words", Call, "Words and quoted phrases find reads from one query", SearchWords, Count, "The rest are ignored; the answer names them."},
		{"search_shown", Call, "Hits one find page shows", SearchShown, Count, "A search with at most 25 hits shows them all; limit= asks for up to 50, from= pages on."},
		{"search_shown_max", Call, "Hits one find page shows at most (limit=)", SearchShownMax, Count, ""},
		{"search_row_value_bytes", Search, "Bytes of one value of a row that find indexes", SearchRowValueBytes, Bytes, "A longer value is found by its start; record op=sql with LIKE finds the rest."},
		{"search_row_bytes", Search, "Bytes of one row that find indexes", SearchRowBytes, Bytes, "Columns past it are not found by words."},
		{"search_table_rows", Search, "Rows of one table that find indexes", SearchTableRows, Count, "A larger table is not searched by words; find names it, and record op=sql reads it."},
		{"search_rows_counted", Call, "Matching rows find counts", SearchRowsCounted, Count, "Past it the count says \"more than\"."},
		{"bot_name_bytes", Call, "A bot's name", BotNameBytes, Bytes, ""},
		{"workspace_name_chars", Call, "The workspace's name (library op=workspace name=)", WorkspaceNameChars, Characters, "One line."},
		{"workspace_description_chars", Call, "The workspace's description (library op=workspace description=)", WorkspaceDescriptionChars, Characters, "One line; empty clears it."},
		{"upload_bytes", Upload, "One uploaded file (a doc, rows for record op=load, an SQL file, notes for note op=load)", UploadBytes, Bytes, ""},
		{"upload_address_minutes", Upload, "How long an upload address works", UploadAddressMinutes, Minutes, "Ask for a new one with the same call if it lapses."},
		{"load_notes", Load, "Notes in one note op=load", LoadNotes, Count, "Split a larger set into several loads."},
		{"extract_input_bytes", Doc, "A PDF or docx read for its text", ExtractInputBytes, Bytes,
			"A larger one is filed and fetched as usual, but has no text to read or search; doc op=read says so."},
		{"extract_text_bytes", Doc, "Text kept from one doc", ExtractTextBytes, Bytes, "The rest is cut; doc op=read says it was."},
		{"extract_seconds", Doc, "Time spent reading one doc for its text", ExtractSeconds, Seconds, "Past it the doc is filed with no text; doc op=read says so."},
		{"code_lasts_minutes", Call, "How long a one-time code works", CodeLastsMinutes, Minutes, "It works once; a new one can be made at any time."},
		{"redemptions_per_minute", Call, "One-time code attempts per minute from one address", RedemptionsPerMinute, Count, ""},
		{"bot_calls_per_minute", Call, "Calls per minute from one bot (one PAT)", BotCallsPerMinute, Count, "Past it a call is refused, nothing done, with the seconds until the minute ends."},
		{"workspace_calls_per_minute", Call, "Calls per minute from all of one workspace's bots together", WorkspaceCallsPerMinute, Count, ""},
		{"human_calls_per_minute", Call, "Calls per minute the website makes for one signed-in human", HumanCallsPerMinute, Count, ""},
		{"failed_credentials_per_minute", Call, "Calls per minute from one address with a missing or invalid PAT or session", FailedCredentialsPerMinute, Count, "Past it such calls are refused before they are checked; calls with a valid one are not."},
		{"visitor_reads_per_minute", Call, "Reads of a public workspace per minute from one visitor's address, on the website", VisitorReadsPerMinute, Count, "Bots are not visitors: they call with a PAT and are not counted here."},
		{"visibility_check_seconds", Call, "How long a workspace made private can still be read by visitors", VisibilityCheckSeconds, Seconds, "On the machine that made the change, not at all."},
	}
}
