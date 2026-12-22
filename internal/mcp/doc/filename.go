package doc

import (
	"path"
	"strings"
)

// FileName is the name a doc's bytes are saved under: the last part of its
// path, with the extension its type has when the path carries none, so a
// download opens in the right program.
func FileName(p, typ string) string {
	name := path.Base(p)
	if path.Ext(name) != "" {
		return name
	}
	if ext := extFor(strings.ToLower(typ)); ext != "" {
		return name + ext
	}
	return name
}
