package input

import (
	"bytes"
	"testing"
)

func TestPlanTextPreservesEscapeSequencesAndUTF8(t *testing.T) {
	pieces := PlanText("hello\x1b[A\x1b[Bworld café\r", 1024, 1000)
	if len(pieces) != 4 {
		t.Fatalf("got %d pieces: %+v", len(pieces), pieces)
	}
	if pieces[0].Text != "hello" {
		t.Fatalf("p0 = %+v", pieces[0])
	}
	if !bytes.Equal(pieces[1].Hex, []byte("\x1b[A\x1b[B")) {
		t.Fatalf("p1 = %q", pieces[1].Hex)
	}
	if pieces[2].Text != "world café" {
		t.Fatalf("p2 = %+v", pieces[2])
	}
	if !bytes.Equal(pieces[3].Hex, []byte("\r")) {
		t.Fatalf("p3 = %q", pieces[3].Hex)
	}
}

func TestByteChunksNeverSplitsCSI(t *testing.T) {
	seq := []byte("\x1b[1;5A\x1b[1;5B")
	chunks := ByteChunks(seq, 7)
	if len(chunks) != 2 || string(chunks[0]) != "\x1b[1;5A" || string(chunks[1]) != "\x1b[1;5B" {
		t.Fatalf("bad split: %q", chunks)
	}
}
