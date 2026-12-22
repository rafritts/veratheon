package doc

import (
	"mime"
	"net/http"
	"path"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/extract"
)

// byExt is the media type a file name's extension says. Only common kinds
// of doc are named; anything else is worked out from the bytes.
var byExt = map[string]string{
	".pdf": extract.TypePDF, ".docx": extract.TypeDocx, ".md": extract.TypeMarkdown, ".markdown": extract.TypeMarkdown,
	".csv": extract.TypeCSV, ".json": extract.TypeJSON, ".txt": extract.TypeText,
	".html": "text/html", ".xlsx": "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
	".pptx": "application/vnd.openxmlformats-officedocument.presentationml.presentation",
	".png":  "image/png", ".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".gif": "image/gif", ".webp": "image/webp",
	".svg": "image/svg+xml", ".mp3": "audio/mpeg", ".wav": "audio/wav", ".mp4": "video/mp4", ".zip": "application/zip",
}

const octetStream = "application/octet-stream"

// cleanType is a media type as stored: lower case, without parameters.
func cleanType(t string) (string, bool) {
	mt, _, err := mime.ParseMediaType(strings.TrimSpace(t))
	if err != nil || !strings.Contains(mt, "/") {
		return "", false
	}
	return mt, true
}

// typeFor works out a type from the name and, when they are at hand, the
// first bytes. A docx sniffs as a zip, so the name decides first.
func typeFor(p string, head []byte) string {
	if t, ok := byExt[strings.ToLower(path.Ext(p))]; ok {
		return t
	}
	if len(head) > 0 {
		if t, ok := cleanType(http.DetectContentType(head)); ok {
			return t
		}
	}
	return octetStream
}

// extFor is the extension a name made for a doc of this type gets.
func extFor(typ string) string {
	best := ""
	for ext, t := range byExt {
		// The shortest wins, then the first in order, so the answer is
		// stable: .md over .markdown, .jpg over .jpeg.
		if t == typ && (best == "" || len(ext) < len(best) || (len(ext) == len(best) && ext < best)) {
			best = ext
		}
	}
	return best
}

// typeWords names a type the way a bot reads it quickly.
func typeWords(typ string) string {
	switch typ {
	case extract.TypePDF:
		return "PDF"
	case extract.TypeDocx:
		return "docx"
	case extract.TypeMarkdown:
		return "Markdown"
	case extract.TypeCSV:
		return "CSV"
	case extract.TypeJSON:
		return "JSON"
	case extract.TypeText:
		return "plain text"
	}
	return typ
}
