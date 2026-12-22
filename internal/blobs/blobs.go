// Package blobs declares what the service needs from blob storage: the
// bytes of docs, which live outside the workspace file (ARCHITECTURE.md
// section 3, VERATHEON_SUPABASE.md section 6). Like internal/storage it is
// shared by several consumers (the doc verb, the orphan sweep, the human
// API's blob listing), so the interface lives here with its adapters:
//
//	blobs/supablobs   Supabase Storage, with the workspace service's restricted key
//	blobs/memblobs    in memory, with fault injection, for tests
//
// A blob is named by its content: <workspace id>/<sha256>. The same bytes
// filed twice are stored once, and a blob is never overwritten. An upload
// a bot sends straight to storage lands first at <workspace id>/upload-<id>,
// because its hash is not known until the service has read it; commit
// copies it to its content name.
package blobs

import (
	"context"
	"io"
	"regexp"
	"strings"
	"time"
)

// Key names the blob holding bytes with this hash (lower-case hex).
func Key(workspaceID, sha256 string) string { return workspaceID + "/" + sha256 }

// UploadKey names where an upload begun with id lands before commit.
func UploadKey(workspaceID, id string) string { return workspaceID + "/upload-" + id }

// Prefix is the folder every blob of a workspace is under.
func Prefix(workspaceID string) string { return workspaceID + "/" }

var (
	hashRe   = regexp.MustCompile(`^[0-9a-f]{64}$`)
	uploadRe = regexp.MustCompile(`^u[0-9a-f]{24}$`)
)

// IsHash reports whether s is a hash as Key takes it.
func IsHash(s string) bool { return hashRe.MatchString(s) }

// IsUploadID reports whether s is an upload id as UploadKey takes it, so a
// bot cannot name any other key through one.
func IsUploadID(s string) bool { return uploadRe.MatchString(s) }

// HashOfKey returns the hash a content key names, or "" for any other key
// (an upload, say).
func HashOfKey(key string) string {
	h := key[strings.LastIndex(key, "/")+1:]
	if IsHash(h) {
		return h
	}
	return ""
}

// Object describes a stored blob without its bytes.
type Object struct {
	Key      string
	Size     int64
	Type     string
	Modified time.Time // when it was stored; blobs are never rewritten
}

// Upload is how a caller outside the service sends bytes straight to
// storage: one request, exactly as described.
type Upload struct {
	Method  string
	URL     string
	Headers [][2]string // name, value, in the order to send them
	Expires time.Time
}

// Store is blob storage as the service uses it.
//
// Errors are *obs.Error values with these codes and no others:
//
//	obs.NotFound          the key does not exist (Get, Head, Copy source)
//	obs.TooLarge          storage refused the size
//	obs.StoreUnreachable  network failure, timeout, 5xx, throttling
//	obs.Internal          anything else, which is a defect
type Store interface {
	// SignPut returns an address its holder can upload size bytes of type
	// to, at key, until about ttl from now. The store may hold it open for
	// longer than asked; Expires says when it really lapses.
	SignPut(ctx context.Context, key string, size int64, typ string, ttl time.Duration) (Upload, error)

	// SignGet returns an address that downloads key for ttl. A non-empty
	// filename is what a browser saves the bytes as.
	SignGet(ctx context.Context, key string, ttl time.Duration, filename string) (url string, expires time.Time, err error)

	// Put stores size bytes from r at key, streaming them. A key that
	// already exists is left as it is and Put succeeds: keys name their
	// content, so the bytes there are the same.
	Put(ctx context.Context, key string, r io.Reader, size int64, typ string) error

	// Get streams the bytes at key. The caller closes the reader.
	Get(ctx context.Context, key string) (io.ReadCloser, Object, error)

	// Head returns a blob's description.
	Head(ctx context.Context, key string) (Object, error)

	// Copy copies src to dst inside the store. A dst that exists is left as
	// it is, as with Put.
	Copy(ctx context.Context, src, dst string) error

	// Delete removes a key. Deleting a missing key is not an error.
	Delete(ctx context.Context, key string) error

	// List returns the blobs directly in a folder (prefix ends in "/"), by
	// key.
	List(ctx context.Context, prefix string) ([]Object, error)
}
