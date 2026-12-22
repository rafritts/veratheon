package sqlite

import (
	"math/rand/v2"
	"testing"
)

// Random allocations and frees never overlap, never pass the arena, and
// once all are freed the arena is whole again.
func TestArenaHandsOutDisjointBlocksAndJoinsThemBack(t *testing.T) {
	const size = 4 << 20
	a, err := newArena(size)
	if err != nil {
		t.Fatal(err)
	}
	type block struct{ off, n int }
	var live []block
	owner := make([]int32, size>>atomLog) // which live block holds each atom, +1
	r := rand.New(rand.NewPCG(1, 2))
	id := int32(0)
	for step := 0; step < 200_000; step++ {
		if len(live) > 0 && (r.IntN(2) == 0 || step%1000 == 999) {
			i := r.IntN(len(live))
			b := live[i]
			for j := b.off >> atomLog; j < (b.off+a.size(b.off))>>atomLog; j++ {
				owner[j] = 0
			}
			a.release(b.off)
			live[i] = live[len(live)-1]
			live = live[:len(live)-1]
			continue
		}
		n := 1 + r.IntN(1<<(6+r.IntN(13))) // 1 B to 512 KiB, mostly small
		off := a.alloc(n)
		if off < 0 {
			continue // full or fragmented: SQLite is told no
		}
		got := a.size(off)
		if got < n || off%got != 0 || off+got > size {
			t.Fatalf("block of %d at %d for %d bytes", got, off, n)
		}
		id++
		for j := off >> atomLog; j < (off+got)>>atomLog; j++ {
			if owner[j] != 0 {
				t.Fatalf("block at %d overlaps a live one", off)
			}
			owner[j] = id
		}
		a.mem[off] = 1 // the mapping is writable
		live = append(live, block{off, n})
		if used, _ := a.stats(); used > size {
			t.Fatalf("used %d of %d", used, size)
		}
	}
	for _, b := range live {
		a.release(b.off)
	}
	if used, _ := a.stats(); used != 0 {
		t.Fatalf("used %d after freeing all", used)
	}
	if off := a.alloc(size); off != 0 {
		t.Fatalf("the whole arena is not one block again: %d", off)
	}
}

func TestArenaRefusesWhatDoesNotFit(t *testing.T) {
	a, err := newArena(1 << 20)
	if err != nil {
		t.Fatal(err)
	}
	if a.alloc(1<<20+1) != -1 {
		t.Fatal("handed out more than the arena")
	}
	off := a.alloc(600 << 10)
	if off < 0 || a.alloc(600<<10) != -1 {
		t.Fatal("two 1 MiB blocks out of a 1 MiB arena")
	}
	defer func() {
		if recover() == nil {
			t.Fatal("a double free went unnoticed")
		}
	}()
	a.release(off)
	a.release(off)
}
