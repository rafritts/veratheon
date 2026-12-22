package queue

import (
	"fmt"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/store"
)

// finishMany is the finish call for every item taken, as one call: each
// item's id and a result to write, and no pass, which is the taker's
// decision per item (passLine says how to make it).
func finishMany(taken []store.QueueItem) answer.Call {
	var parts []string
	for k, it := range taken {
		if k == 3 {
			parts = append(parts, "…")
			break
		}
		parts = append(parts, fmt.Sprintf(`{"id":%d,"result":"…"}`, it.ID))
	}
	return answer.C("queue", "finish", "items", "["+strings.Join(parts, ",")+"]", "request_id", "<new>")
}

// extendMany is the extend call for every item taken, as one call, cut
// as finishMany is: a bot holding several shown only id= could not tell
// extend takes a batch.
func extendMany(taken []store.QueueItem) answer.Call {
	var ids []int64
	for _, it := range taken {
		ids = append(ids, it.ID)
	}
	return answer.C("queue", "extend", "items", idList(ids), "note", "…")
}

// idList is ids as items= takes them, the first three and … for more.
func idList(ids []int64) string {
	var parts []string
	for k, id := range ids {
		if k == 3 {
			parts = append(parts, "…")
			break
		}
		parts = append(parts, ID(id))
	}
	return "[" + strings.Join(parts, ",") + "]"
}
