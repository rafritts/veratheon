// Package upload is how the bulk routes take files larger than a call
// carries: record op=load, record op=sql file= and note op=load. The bytes
// travel straight between the bot and blob storage, by the same signed
// addresses docs use: an upload lands at <workspace>/upload-<id> until the
// change that reads it is kept, and is removed then; one never used is
// swept as an orphan.
package upload

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/blobs"
	"github.com/rafritts/veratheon-tyrant/internal/limits"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
)

// MaxBytes is the blob bucket's file size limit.
const MaxBytes = limits.UploadBytes

// Lasts is how long an upload address works.
const Lasts = limits.UploadAddressMinutes * time.Minute

// NewID is a fresh upload id, such as u0123456789abcdef01234567.
func NewID() string {
	b := make([]byte, 12)
	_, _ = rand.Read(b)
	return "u" + hex.EncodeToString(b)
}

// NoFiles is the refusal on a door that was given no blob storage.
func NoFiles() answer.Answer {
	return answer.Answer{Refusal: &answer.Refusal{Code: obs.BadRequest,
		Why: "Files cannot be sent or fetched through this door. Use the MCP server."}}
}

// Size checks the size= argument of a first call.
func Size(size int) (int64, error) {
	if size < 1 {
		return 0, obs.E(obs.BadRequest, "argument size must be the file's size in bytes", nil)
	}
	if size > MaxBytes {
		return 0, obs.Ef(obs.TooLarge, nil, "argument size is over %d bytes, the largest file blob storage takes: split the file", MaxBytes)
	}
	return int64(size), nil
}

// Address answers with where to upload size bytes and the call that uses
// them once they are there.
func Address(ctx context.Context, files blobs.Store, workspaceID string, size int64, typ, what string, then func(id string) answer.Call) (answer.Answer, error) {
	if files == nil {
		return NoFiles(), nil
	}
	id := NewID()
	up, err := files.SignPut(ctx, blobs.UploadKey(workspaceID, id), size, typ, Lasts)
	if err != nil {
		return answer.Answer{}, err
	}
	next := then(id)
	var w strings.Builder
	fmt.Fprintf(&w, "upload address for %s (%d bytes), valid until %s\n", what, size, up.Expires.UTC().Format("2006-01-02 15:04 UTC"))
	w.WriteString("Send the file in one request, exactly as below, then make the call after it. Nothing changes until that call.\n\n")
	fmt.Fprintf(&w, "  method:  %s\n  url:     %s\n", up.Method, up.URL)
	curl := "curl -sS -X " + up.Method
	for _, h := range up.Headers {
		fmt.Fprintf(&w, "  header:  %s: %s\n", h[0], h[1])
		curl += " -H '" + h[0] + ": " + h[1] + "'"
	}
	fmt.Fprintf(&w, "  body:    the file's raw bytes, exactly %d of them\n\n", size)
	fmt.Fprintf(&w, "  %s --data-binary @<your file> '%s'\n\n", curl, up.URL)
	w.WriteString("then: " + next.String())
	return answer.Answer{Body: w.String(), Next: []answer.Call{next}}, nil
}

// Open streams an upload; missing is a refusal saying how to send it.
func Open(ctx context.Context, files blobs.Store, workspaceID, id string, begin answer.Call) (io.ReadCloser, int64, *answer.Refusal, error) {
	if files == nil {
		return nil, 0, NoFiles().Refusal, nil
	}
	rc, obj, err := files.Get(ctx, blobs.UploadKey(workspaceID, id))
	if obs.CodeOf(err) == obs.NotFound {
		return nil, 0, &answer.Refusal{Code: obs.NotFound, Fix: &begin,
			Why: "Nothing has been uploaded as " + id + ". Send the file to the address you were given, or ask for a new address. Nothing was changed."}, nil
	}
	if err != nil {
		return nil, 0, nil, err
	}
	return rc, obj.Size, nil, nil
}

// Spent removes an upload once the change that read it was kept. It runs
// after the write is accepted, so a write run again still finds it. Kept
// is whether the latest run changed something: a call that only read
// leaves the upload to be used again.
type Spent struct {
	Files blobs.Store
	WS    string
	ID    string
	Kept  bool
}

// After is the verb.Work After hook.
func (u *Spent) After(ctx context.Context) {
	if !u.Kept || u.Files == nil {
		return
	}
	if err := u.Files.Delete(ctx, blobs.UploadKey(u.WS, u.ID)); err != nil {
		obs.Fail(ctx, "remove a used upload", err)
	}
}
