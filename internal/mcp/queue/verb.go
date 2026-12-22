// Package queue is the queue verb: named stacks of work that bots add
// items to, take items from under a lease, finish, fail, and pass on to the
// next queue in the same call. Work moves formally from bot to bot, and the
// human can see every item and its whole journey. Nobody is woken: a bot
// learns there is work from its briefing and queue op=list. See
// VERATHEON_APP.md section 5, "Queues".
//
// Every write uploads the whole workspace file, so a take that finds
// nothing, an add whose keys are all there, a repeated finish and a take
// from a paused queue upload nothing, and take and finish work on many
// items at once.
//
// The human API works through the same functions, so the website and a
// bot always see the same queue.
package queue

import (
	"strconv"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/grants"
	"github.com/rafritts/veratheon-tyrant/internal/limits"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
)

// Verb is the queue tool.
var Verb = verb.Verb{
	Name:    "queue",
	Summary: "Work queues: add items, take them under a lease, finish and pass them on; op=list shows what waits.",
	Ops:     []verb.Op{listOp, readOp, takeOp, finishOp, extendOp, releaseOp, failOp, addOp, endOp, createOp, changeOp, requeueOp, dropOp},
	Forms: "Items are i482; id= takes 482, i482 or #queues/research/482. Send request_id with every take: a retry then returns the same items. " +
		`Many at once: op=add queue=research items=[{"key":"acme","title":"Acme","payload":"…"},…] adds up to 100 (key and title optional).`,
}

// root is what creating a queue is decided on: manage on queues/, which
// the librarian holds as custodian of the area.
var root = grants.Folder(store.FolderQueue)

// folder is what every Grant decision on one queue is made on: a Grant on
// area queues, on queues/ or on queues/<name>/ covers it.
func folder(name string) grants.Target { return grants.Folder(store.FolderQueue + name + "/") }

// Short is how an item is named in answers: i482.
func Short(id int64) string { return "i" + strconv.FormatInt(id, 10) }

// Ref is how an item is referenced in text: #queues/research/482.
func Ref(queue string, id int64) string { return "#" + Path(queue, id) }

// Path is the item's path, as Rules and the trail see it.
func Path(queue string, id int64) string {
	return store.FolderQueue + queue + "/" + strconv.FormatInt(id, 10)
}

// ID is the number as a call argument: 482.
func ID(id int64) string { return strconv.FormatInt(id, 10) }

// ParseID reads 482, i482, #482, queues/research/482 or
// #queues/research/482. The queue in a path is not checked against the
// item's: the number alone names it.
func ParseID(s string) (int64, error) {
	s = strings.TrimPrefix(strings.TrimSpace(s), "#")
	if rest, ok := strings.CutPrefix(s, store.FolderQueue); ok {
		if k := strings.LastIndex(rest, "/"); k >= 0 {
			s = rest[k+1:]
		}
	}
	s = strings.TrimPrefix(s, "i")
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil || n <= 0 {
		return 0, obs.E(obs.BadRequest, "argument id must be an item such as 482, i482 or #queues/research/482", nil)
	}
	return n, nil
}

// idOf reads an id from an argument value, a number or a string.
func idOf(v any) (int64, error) {
	switch n := v.(type) {
	case float64:
		return ParseID(strconv.FormatInt(int64(n), 10))
	case int:
		return ParseID(strconv.Itoa(n))
	case int64:
		return ParseID(strconv.FormatInt(n, 10))
	}
	if s, ok := v.(string); ok {
		return ParseID(s)
	}
	return 0, obs.E(obs.BadRequest, "argument id must be an item such as 482, i482 or #queues/research/482", nil)
}

func idArg(args verb.Args) (int64, error) {
	if v, ok := args["id"]; ok {
		return idOf(v)
	}
	return 0, obs.E(obs.BadRequest, "argument id is required: an item such as 482", nil)
}

// CheckName says whether a queue name is well formed.
func CheckName(arg, s string) (string, error) {
	s = strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(s), store.FolderQueue), "/")
	if s == "" || len(s) > limits.QueueNameBytes || strings.Trim(s, "abcdefghijklmnopqrstuvwxyz0123456789-") != "" {
		return "", obs.Ef(obs.BadRequest, nil, "argument %s must be a queue name: lower case letters, digits and -, at most %d bytes", arg, limits.QueueNameBytes)
	}
	return s, nil
}

func queueArg(args verb.Args) (string, error) {
	s, err := args.Need("queue")
	if err != nil {
		return "", err
	}
	return CheckName("queue", s)
}
