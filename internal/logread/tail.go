package logread

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"
)

// Tail follows the inputs and prints new lines that pass the filters, until
// ctx ends. Files that do not exist yet are picked up when they appear; a
// file that is truncated is read again from the top, and a file that is
// replaced (rotated) is finished and then followed under its new identity.
func (o *Options) Tail(ctx context.Context) error {
	shown := 0
	emit := func(l *Line) {
		if l.IsCall() && !o.match(l) {
			return
		}
		if !l.IsCall() && (o.Verb != "" || o.Outcome != "" ||
			(o.Workspace != "" && l.Str("workspace") != o.Workspace) ||
			(o.Service != "" && l.Service() != o.Service)) {
			return
		}
		shown++
		switch {
		case o.JSON:
			o.raw(l)
		case l.IsCall():
			_, _ = fmt.Fprintln(o.Out, callRow(l))
		case l.Event() == "error":
			o.writeError(o.Out, l)
		default:
			_, _ = fmt.Fprintln(o.Out, eventRow(l))
		}
	}
	st := &readStats{}
	if o.Stdin {
		o.note(fmt.Sprintf("following stdin%s", o.filters()))
		s := &stream{name: "stdin", br: bufio.NewReader(o.In), stats: st}
		for ctx.Err() == nil {
			ok, err := s.next()
			if err != nil {
				return err
			}
			if !ok {
				break
			}
			emit(&s.cur)
		}
		o.note(fmt.Sprintf("tail stopped: %s shown; skipped %d non-JSON lines", plural(shown, "line", "lines"), st.Skipped))
		return nil
	}

	var fol []*follower
	var names, missing []string
	for _, p := range o.files() {
		f := &follower{path: p, name: o.display(p), stats: st}
		f.start()
		fol = append(fol, f)
		if f.file == nil {
			missing = append(missing, f.name)
		} else {
			names = append(names, f.name)
		}
	}
	msg := "following " + strings.Join(names, ", ")
	if len(names) == 0 {
		msg = "following nothing yet"
	}
	if len(missing) > 0 {
		msg += "; missing " + strings.Join(missing, ", ") + " (will pick up when it appears)"
	}
	o.note(msg + o.filters() + "; ctrl-c to stop")

	tick := time.NewTicker(o.PollEvery)
	defer tick.Stop()
	for {
		for _, f := range fol {
			f.poll(emit)
		}
		select {
		case <-ctx.Done():
			for _, f := range fol {
				f.close()
			}
			o.note(fmt.Sprintf("tail stopped: %s shown; skipped %d non-JSON lines", plural(shown, "line", "lines"), st.Skipped))
			return nil
		case <-tick.C:
		}
	}
}

// note prints a status line: stdout for text, stderr under --json.
func (o *Options) note(s string) {
	w := o.Out
	if o.JSON {
		w = o.ErrOut
	}
	_, _ = fmt.Fprintln(w, s)
}

// follower reads one file as it grows.
type follower struct {
	path, name string
	file       *os.File
	info       os.FileInfo
	off        int64
	partial    []byte
	stats      *readStats
}

// start opens the file at its end, so only new lines are shown.
func (f *follower) start() {
	if f.open() {
		f.off, _ = f.file.Seek(0, io.SeekEnd)
	}
}

func (f *follower) open() bool {
	file, err := os.Open(f.path)
	if err != nil {
		return false
	}
	info, err := file.Stat()
	if err != nil {
		_ = file.Close()
		return false
	}
	f.file, f.info, f.off, f.partial = file, info, 0, nil
	return true
}

func (f *follower) close() {
	if f.file != nil {
		_ = f.file.Close()
		f.file = nil
	}
}

// poll emits whatever was appended since the last poll, handling a file
// that appeared, was truncated, or was replaced.
func (f *follower) poll(emit func(*Line)) {
	if f.file == nil {
		if !f.open() {
			return
		}
	}
	cur, err := os.Stat(f.path)
	switch {
	case err != nil || !os.SameFile(cur, f.info):
		// Removed or rotated: finish what the old file holds, then switch.
		f.read(emit)
		f.flush(emit)
		f.close()
		if err == nil && f.open() {
			f.read(emit)
		}
		return
	case cur.Size() < f.off:
		f.off, f.partial = 0, nil
	}
	f.read(emit)
}

func (f *follower) read(emit func(*Line)) {
	buf := make([]byte, 64<<10)
	for {
		n, err := f.file.ReadAt(buf, f.off)
		if n > 0 {
			f.off += int64(n)
			f.partial = append(f.partial, buf[:n]...)
			for {
				i := bytes.IndexByte(f.partial, '\n')
				if i < 0 {
					break
				}
				f.line(f.partial[:i], emit)
				f.partial = f.partial[i+1:]
			}
		}
		if err != nil {
			if !errors.Is(err, io.EOF) {
				f.close()
			}
			return
		}
	}
}

// flush emits a final line that was never terminated.
func (f *follower) flush(emit func(*Line)) {
	if len(f.partial) > 0 {
		f.line(f.partial, emit)
		f.partial = nil
	}
}

func (f *follower) line(b []byte, emit func(*Line)) {
	l, ok := parse(append([]byte(nil), b...), f.name)
	if !ok {
		if len(bytes.TrimSpace(b)) > 0 {
			f.stats.Skipped++
		}
		return
	}
	emit(&l)
}
