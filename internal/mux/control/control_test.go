package control

import (
	"sync"
	"testing"
	"time"
)

type fakeSocket struct {
	mu  sync.Mutex
	bin [][]byte
}

func (f *fakeSocket) SendText([]byte) error   { return nil }
func (f *fakeSocket) Close(int, string) error { return nil }
func (f *fakeSocket) SendBinary(data []byte) error {
	f.mu.Lock()
	f.bin = append(f.bin, append([]byte(nil), data...))
	f.mu.Unlock()
	return nil
}

func TestParseLayoutAndTitleFilter(t *testing.T) {
	panes, err := ParseLayout("b25d,160x48,0,0{80x48,0,0,1,79x48,81,0[79x24,81,0,2,79x23,81,25,3]}")
	if err != nil {
		t.Fatal(err)
	}
	if panes["%1"] != [2]int{80, 48} || panes["%3"] != [2]int{79, 23} {
		t.Fatalf("panes = %+v", panes)
	}
	tf := NewTitleFilter(nil)
	got := tf.Push([]byte("before\x1bkmy-title\x1b\\after"))
	if string(got) != "beforeafter" {
		t.Fatalf("title filter = %q", got)
	}
	got2 := tf.Push([]byte("x\x1bkmy\x1b\x1b\\y"))
	if string(got2) != "xy" {
		t.Fatalf("title filter double-esc = %q", got2)
	}
	if XColour("#101010") != "rgb:1010/1010/1010" {
		t.Fatalf("xcolour = %q", XColour("#101010"))
	}
}

func TestOutputCoalescing(t *testing.T) {
	ws := &fakeSocket{}
	a := &Attachment{ws: ws}
	a.queueOutput([]byte("hello "))
	a.queueOutput([]byte("world"))
	time.Sleep(25 * time.Millisecond)
	ws.mu.Lock()
	defer ws.mu.Unlock()
	if len(ws.bin) != 1 {
		t.Fatalf("expected 1 coalesced frame, got %d", len(ws.bin))
	}
	if string(ws.bin[0]) != "hello world" {
		t.Fatalf("coalesced payload = %q", string(ws.bin[0]))
	}
}

func TestDropOutputVsCloseOutput(t *testing.T) {
	ws := &fakeSocket{}
	a := &Attachment{ws: ws}
	a.queueOutput([]byte("stale"))
	a.dropOutput()
	a.sendSeedBinary([]byte("seed"))
	a.queueOutput([]byte("live"))
	time.Sleep(25 * time.Millisecond)

	ws.mu.Lock()
	got := len(ws.bin)
	var first, second string
	if got >= 1 {
		first = string(ws.bin[0])
	}
	if got >= 2 {
		second = string(ws.bin[1])
	}
	ws.mu.Unlock()
	if got != 2 || first != "seed" || second != "live" {
		t.Fatalf("after dropOutput expected [seed live], got %d frames (%q, %q)", got, first, second)
	}

	a.closeOutput()
	a.queueOutput([]byte("after-close"))
	a.sendSeedBinary([]byte("seed-after-close"))
	time.Sleep(25 * time.Millisecond)

	ws.mu.Lock()
	defer ws.mu.Unlock()
	if len(ws.bin) != 2 {
		t.Fatalf("after closeOutput expected no new frames, got %d", len(ws.bin))
	}
}
