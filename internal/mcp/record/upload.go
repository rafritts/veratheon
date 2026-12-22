package record

import (
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/upload"
)

// Files larger than a call carries travel by internal/mcp/upload. An
// export's address works as long as an upload address does.
const downloadLasts = 10 * time.Minute

// noFiles is the refusal on a door that was given no blob storage.
var noFiles = upload.NoFiles

// newUploadID names an export file as uploads are named.
var newUploadID = upload.NewID
