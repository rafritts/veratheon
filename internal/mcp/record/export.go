package record

import (
	"bufio"
	"context"
	"encoding/csv"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/blobs"
	"github.com/rafritts/veratheon-tyrant/internal/grants"
	"github.com/rafritts/veratheon-tyrant/internal/limits"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/sqlite"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// record op=export writes the whole result of a select to a file in blob
// storage and answers with a short-lived address: the route for a result
// larger than an answer should carry. Rows stream from SQLite through a
// temporary file to storage, never all in memory, under the 60-second
// limit and with no row limit. It takes the write path only to record the
// export in the file; the statement runs under the caller's guard exactly
// as a read does. The file is swept with orphaned blobs after a week.

func (r *records) exportOp() verb.Op {
	return verb.Op{
		Name: "export",
		Summary: "Write the whole result of a select to a csv or json file: a short-lived address for it, " +
			"with the exact row count, columns and size. No row limit; 60 seconds.",
		Mutates: true,
		Args: []verb.Arg{
			{Name: "sql", Type: verb.String, Required: true, Summary: "One select you may run.", Example: "SELECT * FROM general_leads"},
			{Name: "format", Type: verb.String, Summary: "csv (the default) or json."},
		},
		Build: r.buildExport,
	}
}

func (r *records) buildExport(args verb.Args) (verb.Work, error) {
	text, err := args.Need("sql")
	if err != nil {
		return verb.Work{}, err
	}
	if len(text) > sqlite.MaxStatementBytes {
		return verb.Work{}, obs.E(obs.TooLarge, "argument sql is over 1 MB", nil)
	}
	format, err := args.String("format")
	if err != nil {
		return verb.Work{}, err
	}
	format = strings.ToLower(strings.TrimSpace(format))
	if format == "" {
		format = "csv"
	}
	if format != "csv" && format != "json" {
		return verb.Work{}, obs.E(obs.BadRequest, "argument format must be csv or json", nil)
	}
	stmts := split(text)
	if len(stmts) != 1 || !stmts[0].reads() {
		return verb.Work{}, obs.E(obs.BadRequest, "argument sql must be one select: export writes out what a select returns", nil)
	}
	st := stmts[0]
	return verb.Work{Target: subject(stmts), Mutates: true, Run: func(ctx context.Context, tx *workspace.Tx) (answer.Answer, error) {
		return r.runExport(ctx, tx, st, format)
	}}, nil
}

// exported is what writing the file found.
type exported struct {
	cols  []string
	rows  int64
	bytes int64
	reads []string
}

func (r *records) runExport(ctx context.Context, tx *workspace.Tx, st statement, format string) (answer.Answer, error) {
	if r.files == nil {
		return noFiles(), nil
	}
	s, err := newSession(ctx, tx)
	if err != nil {
		return answer.Answer{}, err
	}
	p := plan{stmts: []statement{st}}
	if _, ref, err := s.withCatalogue(ctx, tx.Conn, &p); err != nil || ref != nil {
		return answer.Answer{Refusal: ref}, err
	}
	st = p.stmts[0]
	tmp, err := os.CreateTemp("", "vth-export-*")
	if err != nil {
		return answer.Answer{}, obs.E(obs.Internal, "make a file for an export", err)
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()
	out, ref, err := s.writeExport(ctx, st, format, tmp)
	if err != nil || ref != nil {
		return answer.Answer{Refusal: ref}, err
	}
	s.overrides(ctx, grants.Read, out.reads)
	tx.Count(obs.Counts{RowsReturned: out.rows, Bytes: out.bytes})
	name := exportName(out.reads, format)
	if tx.DryRun {
		return answer.Answer{Body: fmt.Sprintf("dry run: no file was made. The export would hold %s · %s (%s) · %s, %s",
			plural(int(out.rows), "row"), plural(len(out.cols), "column"), strings.Join(out.cols, ", "), strings.ToUpper(format), sizeText(out.bytes)),
			Next: []answer.Call{answer.C("record", "export", "sql", st.text, "format", format)}}, nil
	}
	if _, err := tmp.Seek(0, io.SeekStart); err != nil {
		return answer.Answer{}, obs.E(obs.Internal, "rewind an export", err)
	}
	key := blobs.Prefix(tx.WorkspaceID) + "export-" + strings.TrimPrefix(newUploadID(), "u") + "." + format
	typ := "text/csv"
	if format == "json" {
		typ = "application/json"
	}
	if err := r.files.Put(ctx, key, tmp, out.bytes, typ); err != nil {
		return answer.Answer{}, err
	}
	url, exp, err := r.files.SignGet(ctx, key, downloadLasts, name)
	if err != nil {
		return answer.Answer{}, err
	}
	if err := store.InsertExport(ctx, tx.Conn, store.Export{PrincipalID: tx.Caller.ID, RequestID: tx.RequestID, At: tx.Now,
		Statement: st.text, Reads: out.reads, Format: format, Rows: out.rows, Bytes: out.bytes, BlobKey: key}); err != nil {
		return answer.Answer{}, err
	}
	var b strings.Builder
	fmt.Fprintf(&b, "exported %s · %s (%s) · %s, %s (%d bytes)\n", plural(int(out.rows), "row"), plural(len(out.cols), "column"),
		strings.Join(out.cols, ", "), strings.ToUpper(format), sizeText(out.bytes), out.bytes)
	fmt.Fprintf(&b, "download until %s:\n\n  GET %s\n\n  curl -sS -o %s '%s'\n\n", exp.UTC().Format("2006-01-02 15:04 UTC"), url, name, url)
	if format == "csv" {
		b.WriteString("The first line names the columns; NULL is an empty field; a blob is \\x and its hex. ")
	}
	b.WriteString("The file is kept a week; export again for a fresh address. record op=load takes a file like it into a table.")
	a := answer.Answer{Body: b.String()}
	if len(out.reads) > 0 {
		if a.Where, err = s.whereAll(ctx, out.reads); err != nil {
			return answer.Answer{}, err
		}
		a.Next = append(a.Next, answer.C("record", "describe", "table", out.reads[0]))
	}
	return a, nil
}

// exportLimit is limits.ExportBytes; a test lowers it.
var exportLimit int64 = limits.ExportBytes

var errExportTooBig = obs.E(obs.TooLarge, "an export passed the most one export file may be", nil)

// writeExport runs the select under the caller's guard and streams every
// row into w.
func (s *session) writeExport(ctx context.Context, st statement, format string, w io.Writer) (exported, *answer.Refusal, error) {
	var out exported
	restore, err := sqlite.Harden(ctx, s.tx.Conn, true)
	if err != nil {
		return out, nil, err
	}
	defer restore()
	ro := &readOnly{Access: s.access}
	g, unguard, err := guard(s.tx.Conn, ro)
	if err != nil {
		return out, nil, err
	}
	defer unguard()
	limited, cancel := context.WithTimeout(ctx, fileLimit)
	defer cancel()

	cw := &countingWriter{w: bufio.NewWriterSize(w, 256<<10)}
	enc := newRowWriter(format, cw)
	r := g.stream(limited, st.exec(), func(cols []string, vals []any) error {
		if out.cols == nil {
			out.cols = cols
			if err := enc.begin(cols); err != nil {
				return err
			}
		}
		out.rows++
		if cw.n > exportLimit {
			return errExportTooBig
		}
		return enc.row(vals)
	})
	switch {
	case r.denial != nil && ro.tried:
		return out, misread(ctx, 0, 1), nil
	case r.denial != nil:
		ref, err := s.denied(ctx, st, 0, 1, r.denial)
		return out, ref, err
	case r.stopped:
		return out, &answer.Refusal{Code: obs.Timeout, Why: fmt.Sprintf("The export ran past its time limit of %s after %s and was stopped. "+
			"No file was made. Narrow it with a WHERE, or export it in parts.", fileLimit, plural(int(out.rows), "row"))}, nil
	case errors.Is(r.err, errExportTooBig):
		return out, &answer.Refusal{Code: obs.TooLarge, Why: fmt.Sprintf("The export passed %s, the most one export file may be, after %s, and was stopped. No file was made.",
			mb(int(exportLimit)), plural(int(out.rows), "row")),
			Resend: "export it in parts: narrow it with a WHERE, or page through it with LIMIT and OFFSET"}, nil
	case r.err != nil:
		ref, err := s.failed(ctx, nil, st, 0, 1, r.err)
		return out, ref, err
	}
	if out.cols == nil {
		out.cols = r.cols
		if err := enc.begin(r.cols); err != nil {
			return out, nil, obs.E(obs.Internal, "write an export", err)
		}
	}
	if err := enc.end(); err != nil {
		return out, nil, obs.E(obs.Internal, "write an export", err)
	}
	if err := cw.w.(*bufio.Writer).Flush(); err != nil {
		return out, nil, obs.E(obs.Internal, "write an export", err)
	}
	out.bytes, out.reads = cw.n, r.eff.Reads()
	return out, nil, nil
}

// stream runs q under the guard and hands each row to each, holding one
// row at a time. The guard stays in force until the last row is read.
func (g *guarded) stream(ctx context.Context, q string, each func(cols []string, vals []any) error) result {
	var r result
	g.guard.Begin()
	g.guard.CloseCatalogue()
	rows, err := g.conn.QueryContext(ctx, q)
	if err == nil {
		r.cols, _ = rows.Columns()
		vals := make([]any, len(r.cols))
		ptrs := make([]any, len(vals))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		for rows.Next() {
			if err = ctx.Err(); err != nil {
				break
			}
			if err = rows.Scan(ptrs...); err != nil {
				break
			}
			if valuesSize(vals) > rowBytes {
				err = errRowTooBig
				break
			}
			if err = each(r.cols, vals); err != nil {
				break
			}
		}
		if err == nil {
			err = rows.Err()
		}
		if cerr := rows.Close(); err == nil {
			err = cerr
		}
	}
	r.eff, r.denial = g.guard.End()
	r.err = err
	if err != nil && (errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) || ctx.Err() != nil) {
		r.stopped = true
	}
	return r
}

type countingWriter struct {
	w io.Writer
	n int64
}

func (c *countingWriter) Write(p []byte) (int, error) {
	n, err := c.w.Write(p)
	c.n += int64(n)
	return n, err
}

// rowWriter writes rows as CSV or as a JSON array of objects.
type rowWriter struct {
	format string
	w      io.Writer
	csv    *csv.Writer
	cols   []string
	n      int
	rec    []string
}

func newRowWriter(format string, w io.Writer) *rowWriter { return &rowWriter{format: format, w: w} }

func (e *rowWriter) begin(cols []string) error {
	e.cols = cols
	if e.format == "json" {
		_, err := io.WriteString(e.w, "[")
		return err
	}
	e.csv = csv.NewWriter(e.w)
	e.rec = make([]string, len(cols))
	return e.csv.Write(cols)
}

func (e *rowWriter) row(vals []any) error {
	if e.format == "json" {
		sep := ",\n"
		if e.n == 0 {
			sep = "\n"
		}
		e.n++
		_, err := io.WriteString(e.w, sep+jsonObject(e.cols, vals))
		return err
	}
	for i, v := range vals {
		e.rec[i] = csvField(v)
	}
	return e.csv.Write(e.rec)
}

func (e *rowWriter) end() error {
	if e.format == "json" {
		_, err := io.WriteString(e.w, "\n]\n")
		return err
	}
	e.csv.Flush()
	return e.csv.Error()
}

func csvField(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case []byte:
		return `\x` + hex.EncodeToString(x)
	case int64:
		return strconv.FormatInt(x, 10)
	case float64:
		return strconv.FormatFloat(x, 'g', -1, 64)
	case time.Time:
		return x.UTC().Format(time.RFC3339Nano)
	case string:
		return x
	}
	return fmt.Sprint(v)
}

func exportName(reads []string, format string) string {
	base := "export"
	if len(reads) == 1 {
		base = reads[0]
	}
	return base + "." + format
}

func sizeText(n int64) string {
	switch {
	case n < 1<<10:
		return plural(int(n), "byte")
	case n < 1<<20:
		return strconv.FormatFloat(float64(n)/(1<<10), 'f', 1, 64) + " KB"
	}
	return strconv.FormatFloat(float64(n)/(1<<20), 'f', 1, 64) + " MB"
}
