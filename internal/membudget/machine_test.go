package membudget_test

import (
	"os"
	"regexp"
	"strconv"
	"testing"

	"github.com/rafritts/veratheon-tyrant/internal/membudget"
	"github.com/rafritts/veratheon-tyrant/internal/sqlite"
)

// The parts of the machine's memory agree with each other and with
// fly.toml.
func TestTheMachineAddsUp(t *testing.T) {
	if membudget.SQLiteBytes != sqlite.HeapBytes {
		t.Fatalf("membudget.SQLiteBytes %d, sqlite.HeapBytes %d", membudget.SQLiteBytes, sqlite.HeapBytes)
	}
	if membudget.Baseline+membudget.WorkBytes+membudget.SQLiteBytes != membudget.MachineBytes {
		t.Fatal("the parts do not add up to the machine")
	}
	// Four ordinary SQL turns and the bulk turn fit in the work, with room
	// for requests.
	if 4*sqlite.TurnBytes+sqlite.BulkBytes >= membudget.WorkBytes {
		t.Fatal("the SQL turns alone fill the work budget")
	}
	toml, err := os.ReadFile("../../fly.toml")
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`(?m)^\s*GOMEMLIMIT = "(\d+)MiB"`).FindSubmatch(toml)
	if m == nil {
		t.Fatal("fly.toml sets no GOMEMLIMIT")
	}
	if mib, _ := strconv.Atoi(string(m[1])); int64(mib)<<20 != membudget.GoLimit {
		t.Fatalf("fly.toml GOMEMLIMIT %s MiB, GoLimit %d MiB", m[1], membudget.GoLimit>>20)
	}
}
