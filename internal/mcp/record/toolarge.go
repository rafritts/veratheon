package record

import (
	"errors"
	"fmt"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/limits"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/sqlite"
)

// SQLite stops a bot's statement in two ways that are about size, not about
// what the statement says: a value or row past limits.ValueBytes
// (SQLITE_TOOBIG), and memory past the process's heap limit or a program
// past its most instructions (SQLITE_NOMEM). Both are told in the bot's
// terms, with what to send instead, never as SQLite's bare words.

// sizeRefusal is the refusal for a statement stopped for its size, or nil
// when err is something else.
func sizeRefusal(err error, i, n int) *answer.Refusal {
	switch {
	case errors.Is(err, errRowTooBig):
		return &answer.Refusal{Code: obs.TooLarge,
			Why: fmt.Sprintf("A row %s returned is longer than %s, more than any answer can carry. %s",
				lowerFirst(which(i, n)), mb(rowBytes), nothingApplied(n)),
			Resend: "select fewer or shorter columns: read a long value in pieces with substr(column, 1, 100000) and measure it with length(column)"}
	case sqlite.IsTooBig(err) && !tooLong(err):
		return &answer.Refusal{Code: obs.TooLarge,
			Why: fmt.Sprintf("%s built or read a value longer than %s, the most one value or row may be. %s",
				which(i, n), mb(limits.ValueBytes), nothingApplied(n)),
			Resend: "build smaller values: read a long value in pieces with substr(column, 1, 100000) and measure it with length(column), and split a long group_concat or generated value into several rows"}
	case sqlite.IsNoMem(err):
		return &answer.Refusal{Code: obs.TooLarge,
			Why: fmt.Sprintf("%s needed more memory than SQL may use on this machine, and was stopped. %s",
				which(i, n), nothingApplied(n)),
			Resend: "make it smaller: narrow it with a WHERE or a LIMIT, sort or group on an indexed column, select fewer or shorter columns, or split it into several statements"}
	}
	return nil
}

// sizeMessage is sizeRefusal's reason in a few words, for the routes that
// quote SQLite's message inside their own sentence (a load's rows, an
// undo); "" when err is not about size.
func sizeMessage(err error) string {
	switch {
	case sqlite.IsTooBig(err) && !tooLong(err):
		return "a value is longer than " + mb(limits.ValueBytes) + ", the most one value or row may be"
	case sqlite.IsNoMem(err):
		return "it needed more memory than SQL may use on this machine"
	}
	return ""
}

func lowerFirst(s string) string { return strings.ToLower(s[:1]) + s[1:] }

// tooLong reports SQLite's other SQLITE_TOOBIG: a statement's text past
// its limit, which the service checks before running, so it is not about
// a value.
func tooLong(err error) bool { return strings.Contains(err.Error(), "statement too long") }
