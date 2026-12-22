package workspace

import (
	"container/list"
	"sync"
	"time"
)

// A bot is shown some text whole the first time in a session and one line
// with the call that shows it whole afterwards (a queue's take guide, a
// queue read's takers and adders). A session starts at enter op=briefing:
// the service knows the bot, not the bot's memory, and a bot in a fresh
// context has forgotten the long form.
//
// Two rules shape where "seen" is kept:
//
//   - Reads stay reads. Every write uploads the whole file, so a read-only
//     op (the briefing among them) never writes to remember anything. What
//     a read showed is kept here, in this process's memory, and so is when
//     a caller's session began.
//   - An op that writes anyway (a take) keeps what it showed in the file,
//     beside its change (v_queue_seen), and also notes it here.
//
// The write path reads the file and consults this memory: a caller whose
// session began here (a briefing on this machine) and who has not been
// shown the text since is shown it whole, whatever the file says. After a
// restart, or on another machine, the memory is empty: the file decides,
// which errs toward the short form, still with its pointer, and a read
// shows its text whole once more. Both are acceptable.
//
// Nothing is noted for a dry run, a refusal or a call that failed: marks
// are applied only once the call succeeded, and for a write only once its
// upload was accepted.

// seenLimit is how many callers this process remembers; the least recently
// active is forgotten first. seenKeysLimit is how many texts one caller's
// memory holds before it is emptied.
const (
	seenLimit     = 10000
	seenKeysLimit = 512
)

// Shown is what the caller was shown whole of one text: a digest of it and
// when.
type Shown struct {
	Hash string
	At   time.Time
}

type callerKey struct{ workspace, principal string }

type callerMemory struct {
	key   callerKey
	begun bool // a briefing began the session in this process
	shown map[string]Shown
}

// sessions is the process memory described above.
type sessions struct {
	mu    sync.Mutex
	limit int
	order *list.List // of *callerMemory, most recently used first
	by    map[callerKey]*list.Element
}

func newSessions(limit int) *sessions {
	return &sessions{limit: limit, order: list.New(), by: map[callerKey]*list.Element{}}
}

// get is the caller's memory, made when make is set; nil otherwise when
// there is none. Called with mu held.
func (s *sessions) get(k callerKey, make bool) *callerMemory {
	if e, ok := s.by[k]; ok {
		s.order.MoveToFront(e)
		return e.Value.(*callerMemory)
	}
	if !make {
		return nil
	}
	m := &callerMemory{key: k, shown: map[string]Shown{}}
	s.by[k] = s.order.PushFront(m)
	for s.order.Len() > s.limit {
		last := s.order.Back()
		s.order.Remove(last)
		delete(s.by, last.Value.(*callerMemory).key)
	}
	return m
}

func (s *sessions) lookup(k callerKey, key string) (Shown, bool, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	m := s.get(k, false)
	if m == nil {
		return Shown{}, false, false
	}
	sh, ok := m.shown[key]
	return sh, ok, m.begun
}

// apply records one call's marks.
func (s *sessions) apply(k callerKey, marks seenMarks) {
	if !marks.begin && len(marks.shown) == 0 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	m := s.get(k, true)
	if marks.begin {
		m.begun, m.shown = true, map[string]Shown{}
	}
	for key, sh := range marks.shown {
		if len(m.shown) >= seenKeysLimit {
			m.shown = map[string]Shown{}
		}
		m.shown[key] = sh
	}
}

// seenMarks are one call's notes, applied when it succeeded.
type seenMarks struct {
	begin bool
	shown map[string]Shown
}

func (tx *Tx) seenKey() (callerKey, bool) {
	if tx.seen == nil || tx.Caller.ID == "" {
		return callerKey{}, false
	}
	return callerKey{tx.WorkspaceID, tx.Caller.ID}, true
}

// BeginSession starts the caller's session (enter op=briefing): what it
// was shown before counts as not shown. It writes nothing to the file.
func (tx *Tx) BeginSession() {
	if _, ok := tx.seenKey(); ok && !tx.DryRun {
		tx.marks.begin, tx.marks.shown = true, nil
	}
}

// ShownInSession is what this process remembers showing the caller whole
// under key, and whether a briefing began the caller's session here (when
// it did, a text not remembered was not shown in this session, whatever
// the file says).
func (tx *Tx) ShownInSession(key string) (sh Shown, ok, begun bool) {
	k, has := tx.seenKey()
	if !has {
		return Shown{}, false, false
	}
	if sh, ok := tx.marks.shown[key]; ok {
		return sh, true, true
	}
	if tx.marks.begin {
		return Shown{}, false, true
	}
	return tx.seen.lookup(k, key)
}

// MarkShown notes that the caller was shown the text under key whole,
// once the call succeeds. Nothing is noted for a dry run.
func (tx *Tx) MarkShown(key, hash string) {
	if _, ok := tx.seenKey(); !ok || tx.DryRun {
		return
	}
	if tx.marks.shown == nil {
		tx.marks.shown = map[string]Shown{}
	}
	tx.marks.shown[key] = Shown{Hash: hash, At: tx.Now}
}

// keepMarks applies the call's marks; the caller of runOp calls it once the
// call succeeded.
func (tx *Tx) keepMarks() {
	if k, ok := tx.seenKey(); ok {
		tx.seen.apply(k, tx.marks)
	}
}

// pendingMarks is a write's marks with whom they are for, applied by
// Service.write once the upload was accepted.
type pendingMarks struct {
	seen  *sessions
	key   callerKey
	marks seenMarks
}

func (tx *Tx) pending() pendingMarks {
	k, _ := tx.seenKey()
	return pendingMarks{seen: tx.seen, key: k, marks: tx.marks}
}

func (p pendingMarks) keep() {
	if p.seen != nil && p.key.principal != "" {
		p.seen.apply(p.key, p.marks)
	}
}

// addMarks folds a nested step's marks into its batch's.
func (tx *Tx) addMarks(step seenMarks) {
	if step.begin {
		tx.marks.begin, tx.marks.shown = true, nil
	}
	for key, sh := range step.shown {
		if tx.marks.shown == nil {
			tx.marks.shown = map[string]Shown{}
		}
		tx.marks.shown[key] = sh
	}
}
