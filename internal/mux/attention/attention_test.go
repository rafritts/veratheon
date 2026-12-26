package attention

import "testing"

func TestScannerBellAndOSC(t *testing.T) {
	var events []Event
	s := NewScanner(func(ev Event) { events = append(events, ev) })
	s.Push([]byte("hi\x07\x1b]9;Build done\x07\x1b]9;1;50\x07\x1b]777;notify;Title;Body\x1b\\\x1bPtmux;\x1b\x1b]9;Wrapped\x07\x1b\\"))
	if len(events) != 4 {
		t.Fatalf("got %d events: %+v", len(events), events)
	}
	if events[0].Kind != "bell" {
		t.Fatalf("ev0 = %+v", events[0])
	}
	if events[1].Text != "Build done" {
		t.Fatalf("ev1 = %+v", events[1])
	}
	if events[2].Text != "Title: Body" {
		t.Fatalf("ev2 = %+v", events[2])
	}
	if events[3].Text != "Wrapped" {
		t.Fatalf("ev3 = %+v", events[3])
	}
}

func TestScannerOSC99AndDoubleEscST(t *testing.T) {
	var events []Event
	s := NewScanner(func(ev Event) { events = append(events, ev) })
	// Capability query (p=?), close (p=close), and unfinished chunk (d=0) must not notify.
	s.Push([]byte("\x1b]99;p=?;?\x1b\\\x1b]99;p=close;\x1b\\\x1b]99;d=0;part1\x1b\\\x1b]99;;Real alert\x1b\\"))
	// Non-tmux APC string with \x1b\x1b\\ must still terminate and allow subsequent bell.
	s.Push([]byte("\x1b_abc\x1b\x1b\\\x07"))
	if len(events) != 2 {
		t.Fatalf("got %d events: %+v", len(events), events)
	}
	if events[0].Kind != "notify" || events[0].Text != "Real alert" {
		t.Fatalf("ev0 = %+v", events[0])
	}
	if events[1].Kind != "bell" {
		t.Fatalf("ev1 = %+v", events[1])
	}
}
