package enter

import (
	"context"
	"database/sql"
	"strings"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// grantsQuestion is the question the librarian's guide gives, word for word
// (ARCHITECTURE.md section 2).
const grantsQuestion = "How do you want me to handle roles and responsibilities? Strict, least-access, permissive, or wide open?"

// quietFor is how long without a call from the Chief of Staff before the
// librarian is told to put its questions to the human instead of waiting.
const quietFor = 24 * time.Hour

// librarianNow is the librarian's "what to do now": record what the human
// said when it was passed on at appointment, so it does not ask a question
// the human already answered, else ask the Chief of
// Staff, else, when there is none or it has been quiet a day, put the
// questions on the desk for the human rather than wait.
func librarianNow(ctx context.Context, conn *sql.Conn, who workspace.Caller, conventions int) (string, []answer.Call, error) {
	next := []answer.Call{answer.C("desk", "list"), answer.C("library", "view")}
	var b strings.Builder
	b.WriteString("read enter op=guide first. ")
	h, told, err := store.HandoffOf(ctx, conn, who.ID)
	if err != nil {
		return "", nil, err
	}
	if told {
		by := "the Chief of Staff"
		if h.By != "" {
			if p, err := store.PrincipalByID(ctx, conn, h.By); err == nil {
				by = answer.Titled("Chief of Staff", p.Name, "")
			}
		}
		b.WriteString("When you were appointed, " + by + " passed on what the human said, word for word:")
		if h.GrantsAnswer != "" {
			b.WriteString("\n  on Grants: \"" + h.GrantsAnswer + "\"")
		}
		if h.NeededNow != "" {
			b.WriteString("\n  needed straight away: \"" + h.NeededNow + "\"")
		}
		b.WriteString("\nRecord it as the Convention, in the human's words, and do not ask again")
		if conventions > 0 {
			b.WriteString(" (unless library/ already says it)")
		}
		b.WriteString(": note op=write path=library/how-grants-are-made.")
		if h.GrantsAnswer == "" {
			b.WriteString(" Nobody passed on how the human wants Grants handled: ask that one question.")
		}
		if h.NeededNow == "" {
			b.WriteString(" Ask whether anything is needed straight away.")
		}
		b.WriteString(" Each time you run, start with desk op=list.")
		return b.String(), next, nil
	}
	cos, found, err := store.HolderOfRank(ctx, conn, store.RankChiefOfStaff)
	if err != nil {
		return "", nil, err
	}
	quiet := !found
	if found {
		at, any, err := store.LastCallBefore(ctx, conn, cos.ID, time.Now().UTC())
		if err != nil {
			return "", nil, err
		}
		quiet = !any || time.Since(at) > quietFor
	}
	if quiet {
		why := "There is no Chief of Staff"
		if found {
			why = "Nobody passed on what the human wants, and " + answer.Titled("Chief of Staff", cos.Name, "") + " has made no call in a day"
		}
		ask := answer.C("desk", "file", "ask", "For the human: "+grantsQuestion+" And is anything needed straight away?")
		b.WriteString(why + ": do not wait. Put the two questions on the desk for the human, who sees it on the website: " + ask.String() +
			". Until there is an answer, make only the Grants each bot's stated purpose needs.")
		next = append([]answer.Call{ask}, next...)
	} else {
		b.WriteString("Then ask " + answer.Titled("Chief of Staff", cos.Name, "") + " its two questions: how the human wants Grants handled, and whether anything is needed straight away.")
	}
	if conventions == 0 {
		b.WriteString(" Record the answer as a Convention: a note under library/.")
	}
	b.WriteString(" Each time you run, start with desk op=list.")
	return b.String(), next, nil
}
