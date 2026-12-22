package issue

import (
	"encoding/json"
	"sort"
	"strconv"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/limits"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
)

// MaxComment is the most bytes one comment on an issue carries, as on a
// comment thread.
const MaxComment = limits.CommentBodyBytes

// titleArg reads a title: one line, not empty, at most IssueTitleBytes.
func titleArg(s string) (string, error) {
	s = strings.TrimSpace(s)
	switch {
	case s == "":
		return "", obs.E(obs.BadRequest, "argument title is required: one line saying what is wrong or wanted", nil)
	case strings.ContainsAny(s, "\r\n"):
		return "", obs.E(obs.BadRequest, "argument title is one line; put the rest in body", nil)
	case len(s) > limits.IssueTitleBytes:
		return "", obs.Ef(obs.BadRequest, nil, "argument title is over %d bytes; put the rest in body", limits.IssueTitleBytes)
	}
	return s, nil
}

// bodyArg reads an issue's text, which may be empty.
func bodyArg(s string) (string, error) {
	s = strings.TrimSpace(s)
	if len(s) > limits.IssueBodyBytes {
		return "", obs.Ef(obs.BadRequest, nil, "argument body is over %d bytes; put long material in a note and reference it with #path", limits.IssueBodyBytes)
	}
	return s, nil
}

// textArg reads a comment or a closing note.
func textArg(name, s string, required bool) (string, error) {
	s = strings.TrimSpace(s)
	if s == "" && required {
		return "", obs.Ef(obs.BadRequest, nil, "argument %s is required", name)
	}
	if len(s) > MaxComment {
		return "", obs.Ef(obs.BadRequest, nil, "argument %s is over %d bytes; put long material in a note and reference it with #path", name, MaxComment)
	}
	return s, nil
}

// labelsArg reads labels as a list or one comma-separated string. present
// is false when the call sent none; an empty list clears them. mended is
// the checked: line's words on labels stored in another form than sent,
// "" when none was.
func labelsArg(args verb.Args) (labels []string, mended string, present bool, err error) {
	if !args.Has("labels") {
		return nil, "", false, nil
	}
	var raw []string
	if s, ok := args["labels"].(string); ok && strings.HasPrefix(strings.TrimSpace(s), "[") {
		// A list sent as JSON text: labels="[\"data\", \"bug\"]".
		if err := json.Unmarshal([]byte(s), &raw); err != nil {
			return nil, "", true, obs.E(obs.BadRequest, "argument labels must be a list of words such as [\"finance\", \"bug\"], or finance,bug", nil)
		}
	} else if ok {
		for _, p := range strings.Split(s, ",") {
			if p = strings.TrimSpace(p); p != "" {
				raw = append(raw, p)
			}
		}
	} else {
		list, err := args.List("labels")
		if err != nil {
			return nil, "", true, err
		}
		for _, v := range list {
			s, ok := v.(string)
			if !ok {
				return nil, "", true, obs.E(obs.BadRequest, "argument labels must be a list of words such as [\"finance\", \"bug\"]", nil)
			}
			raw = append(raw, s)
		}
	}
	seen := map[string]bool{}
	labels = []string{}
	var stored []string
	for _, r := range raw {
		l, err := Label(r)
		if err != nil {
			return nil, "", true, err
		}
		if r = strings.TrimSpace(r); r != l {
			stored = append(stored, r+" as "+l)
		}
		if !seen[l] {
			seen[l] = true
			labels = append(labels, l)
		}
	}
	if len(labels) > limits.IssueLabels {
		return nil, "", true, obs.Ef(obs.BadRequest, nil, "argument labels holds over %d labels", limits.IssueLabels)
	}
	sort.Strings(labels)
	if len(stored) > 0 {
		mended = "stored " + strings.Join(stored, ", ")
	}
	return labels, mended, true, nil
}

// labelForm turns the separators bots write into the one a label keeps.
var labelForm = strings.NewReplacer("_", "-", " ", "-")

// Label reads one label: lower-case letters, digits and -, at most
// LabelBytes. Upper case is lowered and _ and spaces become -, so
// sales_metro_businesses is stored, and found, as sales-metro-businesses.
func Label(s string) (string, error) {
	l := labelForm.Replace(strings.ToLower(strings.TrimSpace(s)))
	if l == "" || len(l) > limits.LabelBytes || strings.Trim(l, "abcdefghijklmnopqrstuvwxyz0123456789-") != "" || l[0] == '-' {
		return "", obs.Ef(obs.BadRequest, nil, "argument labels: a label is lower-case letters, digits and -, at most %d bytes, such as finance or needs-data", limits.LabelBytes)
	}
	return l, nil
}

// activeStatus reads a status an issue can be changed to with op=change:
// open, in_progress or blocked. Done and dropped are op=close's.
func activeStatus(s string) (string, error) {
	switch st := strings.ReplaceAll(strings.ToLower(strings.TrimSpace(s)), " ", "_"); st {
	case store.IssueOpen, store.IssueInProgress, store.IssueBlocked:
		return st, nil
	case store.IssueDone, store.IssueDropped:
		return "", obs.Ef(obs.BadRequest, nil, "argument status %s closes the issue: use issue op=close id=… note=… as=%s", st, st)
	}
	return "", obs.E(obs.BadRequest, "argument status must be open, in_progress or blocked", nil)
}

// closeInstead points a change to done or dropped at op=close, which the
// refusal's sentence names: a well-formed status of the wrong op, whose
// fix: line is the close, not op=change's stock example.
func closeInstead(err error, id int64, status, note string) error {
	st := strings.ToLower(strings.TrimSpace(status))
	if st != store.IssueDone && st != store.IssueDropped {
		return err
	}
	if note = strings.TrimSpace(note); note == "" || len(note) > 80 || strings.Contains(note, "\n") {
		note = "…"
	}
	return answer.Redirect(err, answer.C("issue", "close", "id", strconv.FormatInt(id, 10), "note", note, "as", st))
}

// closedStatus reads as= for op=close: done (the default) or dropped.
func closedStatus(s string) (string, error) {
	switch st := strings.ToLower(strings.TrimSpace(s)); st {
	case "", store.IssueDone:
		return store.IssueDone, nil
	case store.IssueDropped:
		return st, nil
	}
	return "", obs.E(obs.BadRequest, "argument as must be done or dropped", nil)
}

// mendLabels makes the labels a call sent valid for a refusal's fix: each
// lower cased with every other run of characters one -, as one
// comma-separated string (sales_metro_businesses → sales-metro-businesses).
func mendLabels(v any) (string, bool) {
	var raw []string
	switch x := v.(type) {
	case string:
		raw = strings.Split(strings.Trim(strings.TrimSpace(x), "[]"), ",")
	case []any:
		for _, e := range x {
			s, ok := e.(string)
			if !ok {
				return "", false
			}
			raw = append(raw, s)
		}
	default:
		return "", false
	}
	seen := map[string]bool{}
	var out []string
	for _, l := range raw {
		l = strings.Trim(strings.TrimSpace(l), `"`)
		if l == "" {
			continue
		}
		m := verb.Hyphenate(l, '-', limits.LabelBytes)
		if m == "" {
			return "", false
		}
		if !seen[m] {
			seen[m] = true
			out = append(out, m)
		}
	}
	if len(out) == 0 || len(out) > limits.IssueLabels {
		return "", false
	}
	return strings.Join(out, ","), true
}
