package obs

import (
	"errors"
	"strings"
	"testing"
)

func TestCodeOfAndChain(t *testing.T) {
	if CodeOf(nil) != OK {
		t.Fatal("nil must be OK")
	}
	if CodeOf(errors.New("plain")) != Internal {
		t.Fatal("an uncoded error must be Internal")
	}
	inner := E(NotFound, "session missing", nil)
	outer := Ef(Conflict, inner, "could not attach %d", 1)
	if CodeOf(outer) != Conflict {
		t.Fatal("outermost code wins")
	}
	if !Is(outer, NotFound) || !Is(outer, Conflict) || Is(outer, BadRequest) {
		t.Fatal("Is must inspect the error chain")
	}
	if !errors.Is(outer, inner) {
		t.Fatal("Unwrap must expose wrapped cause")
	}
	if !strings.Contains(outer.Error(), "conflict: could not attach 1: not_found: session missing") {
		t.Fatalf("unexpected Error(): %q", outer.Error())
	}
	if !strings.Contains(StackOf(outer), "TestCodeOfAndChain") {
		t.Fatalf("stack should name where the error was made, got %q", StackOf(outer))
	}
}
