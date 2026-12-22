package obs

import (
	"io"
	"log"
)

// StdLogger returns a stdlib *log.Logger writing to w for net/http ErrorLog seams.
func StdLogger(w io.Writer) *log.Logger {
	return log.New(w, "", 0)
}
