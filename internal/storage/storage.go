// Package storage declares what the service needs from an object store and
// from the lock, and nothing else. Adapters live in sub-packages:
//
//	storage/s3store    Tigris and any S3-compatible store
//	storage/memstore   in-memory, with fault injection, for tests
//	storage/supalock   the lock in Supabase
//	storage/memlock    in-memory lock for tests
//
// The whole safety argument of Veratheon rests on one method here: Put with
// IfMatch must refuse when the object has changed. An adapter that cannot
// guarantee that must not exist.
package storage

import (
	"context"
	"io"
	"net/url"
	"time"
)

// Keys in the bucket. See VERATHEON_APP.md section 7, "Layout in Tigris".
func CurrentKey(workspaceID string) string { return "workspaces/" + workspaceID + "/current.sqlite" }

// HistoryKind is one of the retained-copy prefixes.
type HistoryKind string

const (
	Hourly HistoryKind = "hourly"
	Daily  HistoryKind = "daily"
	Marked HistoryKind = "marked"
)

// HistoryPrefix is where a workspace's copies of one kind are listed.
func HistoryPrefix(kind HistoryKind, workspaceID string) string {
	return "history/" + string(kind) + "/" + workspaceID + "/"
}

// HistoryKey names one retained copy. The time is UTC, to the second, in a
// form that sorts as text.
func HistoryKey(kind HistoryKind, workspaceID string, at time.Time) string {
	return HistoryPrefix(kind, workspaceID) + at.UTC().Format("20060102T150405Z") + ".sqlite"
}

// DamagedKey is where a file that failed its integrity check is set aside.
func DamagedKey(workspaceID string, at time.Time) string {
	return "damaged/" + workspaceID + "/" + at.UTC().Format("20060102T150405Z") + ".sqlite"
}

// Object describes a stored object without its bytes.
type Object struct {
	Key      string
	ETag     string // opaque; compared only for equality
	Size     int64
	Modified time.Time
}

// PutCondition says when a Put may replace what is there.
type PutCondition struct {
	// IfMatch, when set, requires the object to exist with exactly this ETag.
	IfMatch string
	// IfAbsent requires that no object exists at the key. It is how the very
	// first push of a new workspace is made safe.
	IfAbsent bool
}

// Setting both conditions is a defect and is answered with obs.Internal.
//
// ETags are content hashes, so writing identical bytes gives an identical
// ETag and an IfMatch can succeed against a different write of the same
// content. That is harmless: the stored file is byte-for-byte the one the
// writer built on.

// ObjectStore is the object store as the service uses it.
//
// Errors are *obs.Error values with these codes and no others:
//
//	obs.NotFound          the key does not exist (Get, Head, Copy source)
//	obs.PushRefused       a PutCondition was not met
//	obs.StoreUnreachable  network failure, timeout, 5xx, throttling
//	obs.Internal          anything else, which is a defect
//
// Adapters must not retry a refused condition, and must not turn a timeout
// on Put into success or refusal: the caller decides what an unknown outcome
// means.
type ObjectStore interface {
	// Get streams the object into w and returns its metadata. When
	// ifNoneMatch is non-empty and equals the object's current ETag, nothing
	// is written and notModified is true; Size is then unset, because the
	// store's reply does not carry it.
	Get(ctx context.Context, key, ifNoneMatch string, w io.Writer) (obj Object, notModified bool, err error)

	// Put uploads size bytes from r under the condition and returns the new
	// ETag. r is read from its current position. It is a ReadSeeker so the
	// adapter can sign or retry the transport without buffering the file.
	Put(ctx context.Context, key string, r io.ReadSeeker, size int64, cond PutCondition) (etag string, err error)

	// Head returns an object's metadata.
	Head(ctx context.Context, key string) (Object, error)

	// Copy copies src to dst inside the store, without moving bytes through
	// the service. When ifSrcMatch is non-empty the copy happens only if src
	// still has that ETag, and is refused with obs.PushRefused otherwise.
	Copy(ctx context.Context, src, dst, ifSrcMatch string) error

	// List returns the objects under a prefix, in key order.
	List(ctx context.Context, prefix string) ([]Object, error)

	// Delete removes a key. Deleting a missing key is not an error.
	Delete(ctx context.Context, key string) error

	// SignGet returns an address that lets its holder download the key
	// directly for the given time. A non-empty filename is the name the
	// download is saved under: the answer carries a Content-Disposition
	// naming it.
	SignGet(ctx context.Context, key string, ttl time.Duration, filename string) (url string, err error)
}

// Lock is the lock between machines: one holder per workspace, with a hold
// that lapses on its own. The holder is the one machine that writes the
// workspace; a machine that is refused learns who holds it and hands the
// call there (VERATHEON_APP.md section 7, "The lock"). It is not what keeps
// data safe, so every failure to reach it is reported as
// obs.LockUnreachable and the caller carries on without it.
type Lock interface {
	// Claim tries once to become the holder and returns the holder
	// afterwards: holder itself when it took the lock (or already held
	// it); otherwise the live holder, or, for a free lock reserved for
	// someone else, the one it is reserved for. With want, a refused
	// caller reserves the lock for a few seconds unless it is reserved
	// for another already, and the holder is told so by Keep.
	Claim(ctx context.Context, workspaceID, holder string, hold time.Duration, want bool) (string, error)
	// Keep pushes the hold out and says whether the caller still holds it
	// and whether someone is waiting for it.
	Keep(ctx context.Context, workspaceID, holder string, hold time.Duration) (Kept, error)
	// Release frees the lock if the caller holds it.
	Release(ctx context.Context, workspaceID, holder string) error
}

// Kept is what Keep found.
type Kept string

const (
	KeptHeld   Kept = "held"   // still the holder; nobody waiting
	KeptWanted Kept = "wanted" // still the holder; another waits for it, so let go soon
	KeptLost   Kept = "lost"   // the hold had lapsed
)

// Disposition is the Content-Disposition that saves a download as name:
// a plain ASCII filename for every client, and the exact name in UTF-8
// (RFC 6266) for those that read it.
func Disposition(name string) string {
	plain := make([]rune, 0, len(name))
	for _, r := range name {
		if r < 0x20 || r > 0x7e || r == '"' || r == '\\' {
			r = '_'
		}
		plain = append(plain, r)
	}
	return `attachment; filename="` + string(plain) + `"; filename*=UTF-8''` + url.PathEscape(name)
}
