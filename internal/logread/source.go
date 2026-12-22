package logread

import (
	"bufio"
	"bytes"
	"container/heap"
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/obs"
)

// seekAbove is the file size past which --since binary-searches for its
// starting point instead of reading from the top.
const seekAbove = 256 << 10

// readStats is what a scan saw besides the lines it handed over.
type readStats struct {
	Read    []string // inputs that were read
	Missing []string // inputs that do not exist
	Broken  []string // inputs that could not be opened, with the reason
	Skipped int      // non-JSON lines
}

// stream is one input, read a line at a time.
type stream struct {
	name  string
	br    *bufio.Reader
	close func()
	last  time.Time
	eof   bool
	grep  []byte
	stats *readStats
	cur   Line
}

// next advances to the next decodable line. A line without a time takes the
// time of the line before it, so it stays in place when inputs are merged.
func (s *stream) next() (bool, error) {
	for !s.eof {
		b, err := s.br.ReadBytes('\n')
		if errors.Is(err, io.EOF) {
			s.eof = true
		} else if err != nil {
			return false, obs.E(obs.Internal, "read log input", err)
		}
		if s.grep != nil && !bytes.Contains(b, s.grep) {
			continue
		}
		l, ok := parse(b, s.name)
		if !ok {
			if len(bytes.TrimSpace(b)) > 0 {
				s.stats.Skipped++
			}
			continue
		}
		if l.Time.IsZero() {
			l.Time = s.last
		} else {
			s.last = l.Time
		}
		s.cur = l
		return true, nil
	}
	return false, nil
}

// open prepares every input, noting the missing ones. With a non-zero since,
// large files start near the first line at or after it.
func (o *Options) open(since time.Time) ([]*stream, *readStats) {
	st := &readStats{}
	var out []*stream
	if o.Stdin {
		st.Read = append(st.Read, "stdin")
		out = append(out, &stream{name: "stdin", br: bufio.NewReaderSize(o.In, 64<<10), close: func() {}, stats: st})
		return out, st
	}
	for _, path := range o.files() {
		name := o.display(path)
		f, err := os.Open(path)
		if errors.Is(err, fs.ErrNotExist) {
			st.Missing = append(st.Missing, name)
			continue
		}
		if err != nil {
			st.Broken = append(st.Broken, name+": "+err.Error())
			continue
		}
		if info, err := f.Stat(); err == nil && !since.IsZero() && info.Size() > seekAbove {
			if _, err := f.Seek(seekSince(f, info.Size(), since), io.SeekStart); err != nil {
				_, _ = f.Seek(0, io.SeekStart)
			}
		}
		st.Read = append(st.Read, name)
		out = append(out, &stream{name: name, br: bufio.NewReaderSize(f, 64<<10), close: func() { _ = f.Close() }, stats: st})
	}
	return out, st
}

// scan hands every line at or after since to fn, merged across inputs in
// time order, holding one line per input at a time. fn returns false to stop.
// grep, when set, skips lines that do not contain it before decoding them.
func (o *Options) scan(ctx context.Context, since time.Time, grep []byte, fn func(*Line) bool) (*readStats, error) {
	streams, st := o.open(since)
	o.header(st)
	defer func() {
		for _, s := range streams {
			s.close()
		}
	}()
	h := &streamHeap{}
	for _, s := range streams {
		s.grep = grep
		ok, err := s.next()
		if err != nil {
			return st, err
		}
		if ok {
			heap.Push(h, s)
		}
	}
	for h.Len() > 0 {
		if err := ctx.Err(); err != nil {
			return st, nil
		}
		s := (*h)[0]
		l := s.cur
		if since.IsZero() || !l.Time.Before(since) {
			if !fn(&l) {
				return st, nil
			}
		}
		ok, err := s.next()
		if err != nil {
			return st, err
		}
		if ok {
			heap.Fix(h, 0)
		} else {
			heap.Pop(h)
		}
	}
	return st, nil
}

type streamHeap []*stream

func (h streamHeap) Len() int           { return len(h) }
func (h streamHeap) Less(i, j int) bool { return h[i].cur.Time.Before(h[j].cur.Time) }
func (h streamHeap) Swap(i, j int)      { h[i], h[j] = h[j], h[i] }
func (h *streamHeap) Push(x any)        { *h = append(*h, x.(*stream)) }
func (h *streamHeap) Pop() any {
	old := *h
	s := old[len(old)-1]
	*h = old[:len(old)-1]
	return s
}

// seekSince returns a line-start offset at or before the first line whose
// time is at or after since, assuming the file is written in time order.
// Lines are still filtered by time afterwards, so landing early is harmless.
func seekSince(f io.ReaderAt, size int64, since time.Time) int64 {
	lo, hi := int64(0), size
	for hi-lo > 4096 {
		mid := lo + (hi-lo)/2
		_, t, ok := lineAfter(f, mid, size)
		if ok && t.Before(since) {
			lo = mid
		} else {
			hi = mid
		}
	}
	if lo == 0 {
		return 0
	}
	start, _, ok := lineAfter(f, lo, size)
	if !ok {
		return 0
	}
	return start
}

// lineAfter finds the first line starting at or after off and returns its
// start and time. It looks a few lines further when a line has no time.
func lineAfter(f io.ReaderAt, off, size int64) (int64, time.Time, bool) {
	pos := off
	if off > 0 {
		pos = off - 1
	}
	br := bufio.NewReader(io.NewSectionReader(f, pos, size-pos))
	if off > 0 {
		skip, err := br.ReadBytes('\n')
		if err != nil {
			return 0, time.Time{}, false
		}
		pos += int64(len(skip))
	}
	start := pos
	for range 8 {
		b, err := br.ReadBytes('\n')
		if l, ok := parse(b, ""); ok && !l.Time.IsZero() {
			return start, l.Time, true
		}
		if err != nil {
			break
		}
	}
	return 0, time.Time{}, false
}
