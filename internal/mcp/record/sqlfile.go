package record

import (
	"bufio"
	"context"
	"io"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/blobs"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/upload"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/sqlite"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// record op=sql file=<upload id> runs an uploaded SQL file of any size
// exactly as op=sql runs its statements: under the guard, statement by
// statement, as one transaction, with Rules, risk and history as usual,
// but with the 60-second limit of the routes made for large work. The
// statements are read from the upload one at a time.

func (r *records) buildFile(args verb.Args, declare string) (verb.Work, error) {
	file, err := args.String("file")
	if err != nil {
		return verb.Work{}, err
	}
	if file == "" {
		n, err := args.Int("size", 0)
		if err != nil {
			return verb.Work{}, err
		}
		size, err := upload.Size(n)
		if err != nil {
			return verb.Work{}, err
		}
		return verb.Work{Target: "sql file", Outside: true, Run: func(ctx context.Context, tx *workspace.Tx) (answer.Answer, error) {
			return upload.Address(ctx, r.files, tx.WorkspaceID, size, "text/plain", "a SQL file", func(id string) answer.Call {
				return answer.C("record", "sql", "file", id, "request_id", newRequestID())
			})
		}}, nil
	}
	if !blobs.IsUploadID(file) {
		return verb.Work{}, obs.E(obs.BadRequest, "argument file must be the id an upload address came with, such as u0123456789abcdef01234567", nil)
	}
	p := plan{file: file, text: "file " + file, expect: -1, declare: declare}
	if p.confirm, err = args.String("confirm"); err != nil {
		return verb.Work{}, err
	}
	u := &upload.Spent{Files: r.files, ID: file}
	return verb.Work{Target: "sql file " + file, Mutates: true, After: u.After,
		Run: func(ctx context.Context, tx *workspace.Tx) (answer.Answer, error) {
			u.WS = tx.WorkspaceID
			begin := answer.C("record", "sql", "size", "<the file's size in bytes>")
			rc, _, ref, err := upload.Open(ctx, r.files, tx.WorkspaceID, file, begin)
			if err != nil || ref != nil {
				return answer.Answer{Refusal: ref}, err
			}
			defer rc.Close()
			sr := newStmtReader(rc)
			p.next = sr.next
			a, err := r.runWrite(ctx, tx, p)
			u.Kept = a.Status != nil
			return a, err
		}}, nil
}

// transactionControl reports whether a statement of a file is a BEGIN,
// COMMIT or END, which a file run as one transaction does not need.
func transactionControl(st statement) bool {
	if len(st.toks) == 0 {
		return false
	}
	switch st.toks[0].upper() {
	case "BEGIN", "COMMIT", "END":
		return true
	}
	return false
}

// stmtReader cuts a stream of SQL into statements the way split does,
// holding only what is not yet a whole statement.
type stmtReader struct {
	r       *bufio.Reader
	pending string
	ready   []statement
	eof     bool
}

func newStmtReader(r io.Reader) *stmtReader { return &stmtReader{r: bufio.NewReaderSize(r, 64<<10)} }

func (s *stmtReader) next() (statement, bool, error) {
	for len(s.ready) == 0 {
		if s.eof {
			if strings.TrimSpace(s.pending) != "" {
				st := split(s.pending)
				s.pending = ""
				s.ready = append(s.ready, st...)
				continue
			}
			return statement{}, false, nil
		}
		if err := s.fill(); err != nil {
			return statement{}, false, err
		}
	}
	st := s.ready[0]
	s.ready = s.ready[1:]
	return st, true, nil
}

// fill reads about 64 KB more and moves every whole statement in what is
// pending to ready.
func (s *stmtReader) fill() error {
	var b strings.Builder
	b.WriteString(s.pending)
	for b.Len()-len(s.pending) < 64<<10 {
		line, err := s.r.ReadString('\n')
		b.WriteString(line)
		if err == io.EOF {
			s.eof = true
			break
		}
		if err != nil {
			return obs.E(obs.StoreUnreachable, "read an uploaded SQL file", err)
		}
	}
	text := b.String()
	toks := tokenize(text)
	state, from, cut := uint8(0), 0, 0
	for i, t := range toks {
		state = completeTrans[state][class(t)]
		if t.kind == tkSemi && state == 1 {
			if i > from {
				s.ready = append(s.ready, newStatement(text[toks[from].start:t.start]))
			}
			from, cut = i+1, t.start+1
		}
	}
	s.pending = text[cut:]
	if len(s.pending) > sqlite.MaxStatementBytes {
		return obs.E(obs.TooLarge, "a statement in an uploaded SQL file is over 1 MB", nil)
	}
	return nil
}
