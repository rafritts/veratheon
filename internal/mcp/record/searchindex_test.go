package record

import (
	"fmt"
	"math/rand"
	"testing"

	"github.com/rafritts/veratheon/internal/mcp/verb"
)

// Random changes through the verb (inserts, updates, deletes, columns
// added, dropped and renamed, tables renamed and dropped, undo of earlier
// changes) never leave find's index of rows differing from a rebuild: the
// harness compares the two after every call (world.searchAgrees).
func TestRowIndexMatchesARebuildAfterRandomChanges(t *testing.T) {
	for seed := int64(1); seed <= 3; seed++ {
		t.Run(fmt.Sprint(seed), func(t *testing.T) {
			e := newEnv(t)
			r := rand.New(rand.NewSource(seed))
			words := []string{"invoice", "ledger", "Ada", "Grace", "on-call", "crème brûlée", "p212@example.com", "", "rota"}
			word := func() string { return words[r.Intn(len(words))] }
			e.ok(e.sql(e.tyrant, `CREATE TABLE fin_a (id INTEGER PRIMARY KEY, name TEXT, note TEXT)`, "request_id", "c1"))
			e.ok(e.sql(e.tyrant, `CREATE TABLE fin_k (code TEXT PRIMARY KEY, label TEXT) WITHOUT ROWID`, "request_id", "c2"))
			var undoable []string
			kept, undone := 0, 0
			for i := 0; i < 40; i++ {
				rid := fmt.Sprintf("r%d", i)
				var q string
				switch k := r.Intn(10); {
				case k < 3:
					q = fmt.Sprintf(`INSERT INTO fin_a (name, note) VALUES ('%s', '%s'), ('%s', '%d')`, word(), word(), word(), r.Intn(1000))
					if r.Intn(2) == 0 {
						q = fmt.Sprintf(`INSERT OR REPLACE INTO fin_k VALUES ('k%d', '%s')`, r.Intn(6), word())
					}
				case k < 5:
					q = fmt.Sprintf(`UPDATE fin_a SET note = '%s' WHERE id %% 3 = %d`, word(), r.Intn(3))
					if r.Intn(2) == 0 {
						q = fmt.Sprintf(`UPDATE fin_k SET code = code || 'x', label = '%s' WHERE code = 'k%d'`, word(), r.Intn(6))
					}
				case k < 6:
					q = fmt.Sprintf(`DELETE FROM fin_a WHERE id %% 4 = %d`, r.Intn(4))
				case k < 7:
					q = `UPDATE fin_a SET id = id + 1000 WHERE id = (SELECT max(id) FROM fin_a)`
				case k < 8 && len(undoable) > 0:
					change := undoable[len(undoable)-1]
					undoable = undoable[:len(undoable)-1]
					if !e.do(e.a, e.tyrant, "undo", verb.Args{"change": change, "request_id": rid}).Refused() {
						undone++
					}
					continue
				case k < 9:
					switch r.Intn(4) {
					case 0:
						q = fmt.Sprintf(`ALTER TABLE fin_a ADD COLUMN c%d TEXT DEFAULT '%s'`, i, word())
					case 1:
						q = fmt.Sprintf(`ALTER TABLE fin_a RENAME COLUMN note TO note%d`, i)
					case 2:
						q = fmt.Sprintf(`ALTER TABLE fin_a RENAME TO fin_b%d; INSERT INTO fin_b%d (name) VALUES ('rota'); ALTER TABLE fin_b%d RENAME TO fin_a`, i, i, i)
						if r.Intn(2) == 0 {
							q = fmt.Sprintf(`ALTER TABLE fin_k RENAME TO fin_k%d`, i)
						}
					default:
						q = `CREATE TABLE IF NOT EXISTS fin_c (x TEXT); INSERT INTO fin_c VALUES ('` + word() + `'); DROP TABLE fin_c`
					}
				default:
					q = `DROP TABLE IF EXISTS fin_k; CREATE TABLE fin_k (code TEXT PRIMARY KEY, label TEXT) WITHOUT ROWID; INSERT INTO fin_k VALUES ('k1', 'invoice')`
				}
				a := e.sql(e.tyrant, q, "request_id", rid)
				if a.Refused() {
					continue
				}
				kept++
				if m := changeInText.FindStringSubmatch(a.Render()); m != nil {
					undoable = append(undoable, m[1])
				}
			}
			if kept < 20 || undone == 0 {
				t.Fatalf("only %d changes kept and %d undone: the test proves little", kept, undone)
			}
		})
	}
}
