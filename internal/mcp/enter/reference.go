package enter

import (
	"context"
	"database/sql"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/issue"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// writeReference is the briefing's reference: one line per verb family,
// holding the calls bots make straight from it, and the call that says
// more. The issue line offers the plain list, not for=me: a bot about to
// report a problem needs to see what is already reported, not only its
// own, or it reports it again; the issue plate keeps for=me.
func writeReference(ctx context.Context, conn *sql.Conn, who workspace.Caller, line func(string, ...any)) error {
	line("\nReference (each line ends with the call that says more):")
	line("  find q=\"<words>\" searches all you may read, table rows too · find op=help")
	line("  look at=<path, #table or @name> · look op=help")
	line("  note op=write path=… body=… sources=[…]; in any text #general/plan links a note, @%s a bot or group · note op=help", who.Name)
	if ok, err := issue.MayRead(ctx, conn, who); err != nil {
		return err
	} else if ok {
		line("  issue op=open title=… body=… assign=@bot labels=a,b; op=list; op=comment; #issues/14 links one · issue op=help")
	}
	if n, err := store.QueueCount(ctx, conn); err != nil {
		return err
	} else if n > 0 || byRank(who.Rank) {
		line("  queue op=list; take with request_id, finish with result= and pass=; queue op=add queue=… items=[…] · enter op=guide topic=work")
	}
	line("  record op=sql runs SQLite's SQL under your Grants; a change carries a request_id, new each change and the same on a retry · record op=help")
	line("  doc op=add bytes=<base64> files a PDF or docx (to 512 KB) and extracts its text · doc op=help")
	line("  limits: enter op=guide topic=limits")
	if byRank(who.Rank) {
		line("  moving data in: enter op=guide topic=moving-in, before any load")
	}
	return nil
}
