package enter

import (
	"context"
	"database/sql"

	"github.com/rafritts/veratheon/internal/workspace"
)

func writeReference(ctx context.Context, conn *sql.Conn, who workspace.Caller, line func(string, ...any)) error {
	line("\nReference (each line ends with the call that says more):")
	line("  find q=\"<words>\" searches all notes, docs, records, issues, comments, and queues · find op=help")
	line("  look at=<path or #table> · look op=help")
	line("  note op=write path=… body=… sources=[…]; #general/plan links a note, @human/@tyrant mentions · note op=help")
	line("  issue op=open title=… body=… assign=@tyrant labels=a,b; op=list; op=comment; #issues/14 links one · issue op=help")
	line("  queue op=list; take with request_id, finish with result= and pass=; queue op=add queue=… items=[…] · enter op=guide topic=work")
	line("  record op=sql runs SQLite SQL; a change carries a request_id, new each change and the same on a retry · record op=help")
	line("  doc op=add bytes=<base64> files a PDF or docx (to 512 KB) and extracts its text · doc op=help")
	line("  library op=area / op=rule / op=view / op=workspace organizes areas, Rules, and settings · library op=help")
	line("  watch op=overview / op=digest / op=log / op=health inspects workspace history and health · watch op=help")
	line("  limits: enter op=guide topic=limits · moving data in: enter op=guide topic=moving-in")
	return nil
}
