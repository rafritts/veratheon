// Package itempath checks the paths and folders a bot sends for notes and
// docs, and reads the folder a path sits in.
package itempath

import (
	"strings"
	"unicode"

	"github.com/rafritts/veratheon-tyrant/internal/limits"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
)

const (
	maxPathBytes    = limits.NotePathBytes
	maxSegmentBytes = limits.PathSegmentBytes
)

// Clean normalises and checks a note's path, as argument arg. Leading
// slashes and surrounding spaces are dropped; anything else that is wrong
// is refused, never guessed at.
func Clean(arg, p string) (string, error) {
	p = strings.TrimLeft(strings.TrimSpace(p), "/")
	if p == "" {
		return "", obs.Ef(obs.BadRequest, nil, "argument %s is empty", arg)
	}
	if strings.HasSuffix(p, "/") {
		return "", obs.Ef(obs.BadRequest, nil, "argument %s names a folder; a note's path does not end in /", arg)
	}
	if err := reserved(arg, p); err != nil {
		return "", err
	}
	return p, checkSegments(arg, p)
}

// reserved refuses a path in a folder that holds no notes or docs: issues/
// holds issues, and queues/ holds work queues. A note or doc already
// stored there by a file older than those areas stays stored, but is not
// reachable by path.
func reserved(arg, p string) error {
	switch {
	case strings.HasPrefix(p, store.FolderIssue):
		rest := strings.TrimPrefix(p, store.FolderIssue)
		if rest != "" && strings.Trim(rest, "0123456789") == "" {
			return answer.Redirect(obs.Ef(obs.BadRequest, nil, "argument %s is under issues/, which holds issues, not notes or docs: issue op=read id=%s", arg, rest),
				answer.C("issue", "read", "id", rest))
		}
		return answer.Redirect(obs.Ef(obs.BadRequest, nil, "argument %s is under issues/, which holds issues, not notes or docs: issue op=list shows them", arg),
			answer.C("issue", "list"))
	case strings.HasPrefix(p, store.FolderQueue):
		if name, _, _ := strings.Cut(strings.TrimPrefix(p, store.FolderQueue), "/"); name != "" {
			return answer.Redirect(obs.Ef(obs.BadRequest, nil, "argument %s is under queues/, which holds work queues, not notes or docs: queue op=read queue=%s shows it", arg, name),
				answer.C("queue", "read", "queue", name))
		}
		return answer.Redirect(obs.Ef(obs.BadRequest, nil, "argument %s is under queues/, which holds work queues, not notes or docs: queue op=list shows them", arg),
			answer.C("queue", "list"))
	}
	return nil
}

// CleanFolder normalises a folder: "" is the whole workspace, anything else
// ends in "/".
func CleanFolder(arg, p string) (string, error) {
	p = strings.Trim(strings.TrimSpace(p), "/")
	if p == "" {
		return "", nil
	}
	return p + "/", checkSegments(arg, p)
}

func checkSegments(arg, p string) error {
	if len(p) > maxPathBytes {
		return obs.Ef(obs.BadRequest, nil, "argument %s is longer than %d bytes", arg, maxPathBytes)
	}
	for _, seg := range strings.Split(p, "/") {
		switch {
		case seg == "":
			return obs.Ef(obs.BadRequest, nil, "argument %s has an empty segment (//)", arg)
		case seg == "." || seg == "..":
			return obs.Ef(obs.BadRequest, nil, "argument %s may not contain . or .. segments", arg)
		case len(seg) > maxSegmentBytes:
			return obs.Ef(obs.BadRequest, nil, "argument %s has a segment longer than %d bytes", arg, maxSegmentBytes)
		}
		if strings.IndexFunc(seg, badRune) >= 0 {
			return obs.Ef(obs.BadRequest, nil, "argument %s may hold only letters, digits, - _ . and /", arg)
		}
	}
	return nil
}

func badRune(r rune) bool {
	return !(unicode.IsLetter(r) || unicode.IsDigit(r) || r == '-' || r == '_' || r == '.' || r == '/')
}

// BadChars says p holds a character no path may: a space, a colon.
func BadChars(p string) bool { return strings.IndexFunc(p, badRune) >= 0 }

// Mend is a path's refused value slugged, for the refusal's fix: lower
// cased, spaces to -, other characters a path may not hold dropped, runs
// of - made one ("general/Outreach: Kestrel" → general/outreach-kestrel).
// A closer refused for the colon in "Outreach: Kestrel Couriers" was shown
// path=general/plan, unrelated to what it sent (trial 19).
func Mend(v any) (string, bool) {
	s, ok := v.(string)
	if !ok {
		return "", false
	}
	segs := strings.Split(strings.Trim(strings.TrimSpace(s), "/"), "/")
	for i, seg := range segs {
		var b strings.Builder
		for _, r := range strings.ToLower(seg) {
			switch {
			case unicode.IsSpace(r) || r == '-':
				if b.Len() > 0 && !strings.HasSuffix(b.String(), "-") {
					b.WriteByte('-')
				}
			case !badRune(r):
				b.WriteRune(r)
			}
		}
		segs[i] = strings.TrimRight(b.String(), "-")
	}
	m := strings.Join(segs, "/")
	if _, err := Clean("path", m); m == s || err != nil {
		return "", false
	}
	return m, true
}

// FolderOf is the folder a note sits in, "" at the top.
func FolderOf(path string) string {
	return path[:strings.LastIndex(path, "/")+1]
}
