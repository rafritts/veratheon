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
