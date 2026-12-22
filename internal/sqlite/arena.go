package sqlite

import (
	"encoding/binary"
	"math/bits"
	"sync"
	"syscall"
	"unsafe"
)

// An arena is the one region of memory SQLite allocates from, for the
// whole process: a buddy allocator (as SQLite's own memsys5, which the
// driver does not build) over a fixed mapping made once at start. SQLite's
// heap limit counts what SQLite asked for, not what an allocator keeps
// resident: over the driver's general allocator (modernc.org/memory, size
// classes of powers of two in 64 KiB slabs) 159 MiB counted was measured at
// about 340 MiB resident. Over the arena, SQLite can never hold more than
// the mapping, however it fragments it: the bound is by construction.
//
// Blocks are powers of two from one atom up, each aligned to its size. A
// free block holds its free-list links in its first 8 bytes; ctrl holds,
// for the first atom of each block, its size and whether it is free, and 0
// for every other atom.
type arena struct {
	mu      sync.Mutex
	mem     []byte
	base    uintptr
	nAtom   int
	ctrl    []byte
	free    [arenaLevels]int32 // the first free block of each size, or -1
	used    int64
	maxUsed int64
}

const (
	atomLog     = 6 // 64-byte atoms: SQLite's small allocations are many
	atomBytes   = 1 << atomLog
	arenaLevels = 32
	ctrlFree    = 0x80
	ctrlUsed    = 0x40
	ctrlLevel   = 0x3f
)

func newArena(size int) (*arena, error) {
	mem, err := syscall.Mmap(-1, 0, size, syscall.PROT_READ|syscall.PROT_WRITE, syscall.MAP_ANON|syscall.MAP_PRIVATE)
	if err != nil {
		return nil, err
	}
	a := &arena{mem: mem, base: uintptr(unsafe.Pointer(&mem[0])), nAtom: size >> atomLog}
	a.ctrl = make([]byte, a.nAtom)
	for i := range a.free {
		a.free[i] = -1
	}
	for i := 0; i < a.nAtom; {
		k := arenaLevels - 1
		for k > 0 && (i&(1<<k-1) != 0 || i+1<<k > a.nAtom) {
			k--
		}
		a.push(int32(i), k)
		i += 1 << k
	}
	return a, nil
}

func (a *arena) link(i int32) []byte { return a.mem[int(i)<<atomLog:] }

func (a *arena) next(i int32) int32 { return int32(binary.LittleEndian.Uint32(a.link(i))) }
func (a *arena) prev(i int32) int32 { return int32(binary.LittleEndian.Uint32(a.link(i)[4:])) }
func (a *arena) setNext(i, v int32) { binary.LittleEndian.PutUint32(a.link(i), uint32(v)) }
func (a *arena) setPrev(i, v int32) { binary.LittleEndian.PutUint32(a.link(i)[4:], uint32(v)) }

func (a *arena) push(i int32, k int) {
	a.ctrl[i] = ctrlFree | byte(k)
	h := a.free[k]
	a.setNext(i, h)
	a.setPrev(i, -1)
	if h >= 0 {
		a.setPrev(h, i)
	}
	a.free[k] = i
}

func (a *arena) unlink(i int32, k int) {
	n, p := a.next(i), a.prev(i)
	if p >= 0 {
		a.setNext(p, n)
	} else {
		a.free[k] = n
	}
	if n >= 0 {
		a.setPrev(n, p)
	}
	a.ctrl[i] = 0
}

// level is the block size that holds n bytes, in atoms as a power of two.
func level(n int) int {
	if n <= atomBytes {
		return 0
	}
	return bits.Len(uint(n-1)) - atomLog
}

// alloc returns the offset of a block of at least n bytes, or -1.
func (a *arena) alloc(n int) int {
	k := level(n)
	if k >= arenaLevels {
		return -1
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	j := k
	for j < arenaLevels && a.free[j] < 0 {
		j++
	}
	if j == arenaLevels {
		return -1
	}
	i := a.free[j]
	a.unlink(i, j)
	for j > k {
		j--
		a.push(i+1<<j, j)
	}
	a.ctrl[i] = ctrlUsed | byte(k)
	a.used += atomBytes << k
	a.maxUsed = max(a.maxUsed, a.used)
	return int(i) << atomLog
}

// release gives back the block at off, joining it with its free buddies.
func (a *arena) release(off int) {
	a.mu.Lock()
	defer a.mu.Unlock()
	i := int32(off >> atomLog)
	c := a.ctrl[i]
	if off&(atomBytes-1) != 0 || c&ctrlUsed == 0 {
		panic("sqlite: freeing memory the arena did not hand out")
	}
	k := int(c & ctrlLevel)
	a.used -= atomBytes << k
	a.ctrl[i] = 0
	for k < arenaLevels-1 {
		b := i ^ 1<<k
		if int(b)+1<<k > a.nAtom || a.ctrl[b] != ctrlFree|byte(k) {
			break
		}
		a.unlink(b, k)
		i = min(i, b)
		k++
	}
	a.push(i, k)
}

func (a *arena) size(off int) int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return atomBytes << (a.ctrl[off>>atomLog] & ctrlLevel)
}

// offset turns a pointer SQLite holds back into an offset in the arena.
func (a *arena) offset(p uintptr) int {
	if p < a.base || p >= a.base+uintptr(len(a.mem)) {
		panic("sqlite: a pointer outside the arena")
	}
	return int(p - a.base)
}

func (a *arena) usedNow() int64 {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.used
}

func (a *arena) stats() (used, highwater int64) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.used, a.maxUsed
}
