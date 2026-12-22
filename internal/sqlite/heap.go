package sqlite

import (
	"fmt"
	"unsafe"

	"modernc.org/libc"
	sqlite3 "modernc.org/sqlite/lib"
)

// HeapBytes is SQLite's memory, for the whole process: the arena (arena.go)
// every allocation SQLite makes comes from, mapped once at start. Page
// caches, sorts, temporary tables and the values one statement builds all
// live in it, so SQLite's resident memory can never pass it. Past it an
// allocation fails and the statement asking for it stops with
// SQLITE_NOMEM, which a bot is told as too much memory (memoryRefusal in
// internal/mcp/record), instead of the machine running out. Above the soft
// limit SQLite gives page-cache memory back first. The machine's whole
// budget is in internal/membudget; change them together.
const (
	HeapBytes     = 96 << 20
	HeapSoftBytes = 64 << 20
)

var (
	heap    *arena
	methods sqlite3.Tsqlite3_mem_methods
)

// The driver builds SQLite without memory accounting
// (SQLITE_DEFAULT_MEMSTATUS=0), and without it SQLite ignores its heap
// limits; and over the driver's own allocator SQLite's memory is not
// bounded by what it counts. Both can only be set before SQLite
// initialises, which it does when the first connection opens: so here, in
// init, before any package can open one. A failure stops the process, as
// the service must not run without the bound.
func init() {
	var err error
	if heap, err = newArena(HeapBytes); err != nil {
		panic(fmt.Sprintf("sqlite: cannot map SQLite's memory: %v", err))
	}
	tls := libc.NewTLS()
	defer tls.Close()
	va := libc.Xmalloc(tls, 8)
	if va == 0 {
		panic("sqlite: cannot allocate memory to configure SQLite's memory")
	}
	defer libc.Xfree(tls, va)
	// SQLite copies the methods; a package variable does not move.
	methods = sqlite3.Tsqlite3_mem_methods{
		FxMalloc:   cFunc(xMalloc),
		FxFree:     cFunc(xFree),
		FxRealloc:  cFunc(xRealloc),
		FxSize:     cFunc(xSize),
		FxRoundup:  cFunc(xRoundup),
		FxInit:     cFunc(xInit),
		FxShutdown: cFunc(xShutdown),
	}
	if rc := sqlite3.Xsqlite3_config(tls, sqlite3.SQLITE_CONFIG_MALLOC, libc.VaList(va, uintptr(unsafe.Pointer(&methods)))); rc != sqlite3.SQLITE_OK {
		panic(fmt.Sprintf("sqlite: setting SQLite's allocator failed (%d): SQLite was initialised first", rc))
	}
	if rc := sqlite3.Xsqlite3_config(tls, sqlite3.SQLITE_CONFIG_MEMSTATUS, libc.VaList(va, int32(1))); rc != sqlite3.SQLITE_OK {
		panic(fmt.Sprintf("sqlite: turning on memory accounting failed (%d): SQLite was initialised first", rc))
	}
	sqlite3.Xsqlite3_hard_heap_limit64(tls, HeapBytes)
	sqlite3.Xsqlite3_soft_heap_limit64(tls, HeapSoftBytes)
	if got := sqlite3.Xsqlite3_hard_heap_limit64(tls, -1); got != HeapBytes {
		panic(fmt.Sprintf("sqlite: hard heap limit is %d, want %d", got, HeapBytes))
	}
}

// cFunc is a Go function as the C code the driver is translated from calls
// it: the representation modernc.org/sqlite itself uses for callbacks.
func cFunc[T any](f T) uintptr { return *(*uintptr)(unsafe.Pointer(&struct{ f T }{f})) }

func xMalloc(t *libc.TLS, n int32) uintptr {
	if isBot(t) && heap.usedNow()+int64(atomBytes<<level(int(n))) > BotHeapBytes {
		return 0
	}
	off := heap.alloc(int(n))
	if off < 0 {
		return 0
	}
	return heap.base + uintptr(off)
}

func xFree(_ *libc.TLS, p uintptr) {
	if p != 0 {
		heap.release(heap.offset(p))
	}
}

func xRealloc(t *libc.TLS, p uintptr, n int32) uintptr {
	if p == 0 {
		return xMalloc(t, n)
	}
	off := heap.offset(p)
	had := heap.size(off)
	if level(int(n)) == level(had) {
		return p
	}
	if isBot(t) && heap.usedNow()-int64(had)+int64(atomBytes<<level(int(n))) > BotHeapBytes {
		return 0
	}
	to := heap.alloc(int(n))
	if to < 0 {
		return 0
	}
	c := min(had, int(n))
	copy(heap.mem[to:to+c], heap.mem[off:off+c])
	heap.release(off)
	return heap.base + uintptr(to)
}

func xSize(_ *libc.TLS, p uintptr) int32 {
	if p == 0 {
		return 0
	}
	return int32(heap.size(heap.offset(p)))
}

func xRoundup(_ *libc.TLS, n int32) int32 {
	k := level(int(n))
	if k >= arenaLevels || atomBytes<<k > HeapBytes {
		return n
	}
	return int32(atomBytes << k)
}

func xInit(*libc.TLS, uintptr) int32 { return sqlite3.SQLITE_OK }
func xShutdown(*libc.TLS, uintptr)   {}

// HeapUsed is the memory SQLite holds now, across every connection.
func HeapUsed() int64 {
	tls := libc.NewTLS()
	defer tls.Close()
	return sqlite3.Xsqlite3_memory_used(tls)
}

// HeapHighwater is the most memory SQLite has held at once since the last
// reset, across every connection; reset starts a new count.
func HeapHighwater(reset bool) int64 {
	tls := libc.NewTLS()
	defer tls.Close()
	r := int32(0)
	if reset {
		r = 1
	}
	return sqlite3.Xsqlite3_memory_highwater(tls, r)
}

// ArenaUsed is what SQLite's arena hands out now, and the most at once.
func ArenaUsed() (used, highwater int64) { return heap.stats() }
