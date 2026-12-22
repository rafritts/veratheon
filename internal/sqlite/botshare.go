package sqlite

import (
	"database/sql"
	"reflect"
	"sync"
	"sync/atomic"
	"unsafe"

	"modernc.org/libc"
)

// BotHeapBytes is the part of SQLite's arena a bot's statements may hold
// together. The rest is the service's own: its connections' page caches
// and its own statements (a change's history, the principal it reads to
// answer a call) must not fail because a bot's sort filled the arena, in
// this workspace or another. Past it the bot's statement stops with
// SQLITE_NOMEM, which the bot is told as too much memory.
const BotHeapBytes = HeapBytes - 24<<20

// bots are the connections running a bot's statement now, by the
// per-connection state SQLite's allocator is called with.
var (
	bots    sync.Map // *libc.TLS → struct{}
	botsNow atomic.Int32
)

func isBot(t *libc.TLS) bool {
	if t == nil || botsNow.Load() == 0 {
		return false
	}
	_, ok := bots.Load(t)
	return ok
}

// markBot marks conn as running a bot's statement until the returned
// function is called.
func markBot(conn *sql.Conn) (unmark func(), err error) {
	var t *libc.TLS
	err = conn.Raw(func(dc any) error {
		t = connTLS(dc)
		return nil
	})
	if err != nil || t == nil {
		return func() {}, err
	}
	bots.Store(t, struct{}{})
	botsNow.Add(1)
	var once sync.Once
	return func() {
		once.Do(func() {
			bots.Delete(t)
			botsNow.Add(-1)
		})
	}, nil
}

// connTLS is the driver connection's own state, which SQLite's allocator
// is called with for every allocation made on that connection. The driver
// does not export it; TestBotShareFindsTheConnection fails if a driver
// upgrade moves it.
func connTLS(dc any) *libc.TLS {
	v := reflect.ValueOf(dc)
	if v.Kind() != reflect.Pointer || v.Elem().Kind() != reflect.Struct {
		return nil
	}
	f := v.Elem().FieldByName("tls")
	if !f.IsValid() || f.Type() != reflect.TypeFor[*libc.TLS]() {
		return nil
	}
	return *(**libc.TLS)(unsafe.Pointer(f.UnsafeAddr()))
}
