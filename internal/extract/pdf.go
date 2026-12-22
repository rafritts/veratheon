package extract

import (
	"context"
	"io"
	"strconv"
	"strings"

	"github.com/ledongthuc/pdf"
)

// PageMark heads each page's text, so a reader can give a long PDF's
// outline by page: "[page 3]" on a line of its own.
func PageMark(n int) string { return "[page " + strconv.Itoa(n) + "]" }

// IsPageMark reports whether a line is a PageMark, and which page.
func IsPageMark(line string) (int, bool) {
	rest, ok := strings.CutPrefix(line, "[page ")
	if !ok || !strings.HasSuffix(rest, "]") {
		return 0, false
	}
	n, err := strconv.Atoi(strings.TrimSuffix(rest, "]"))
	return n, err == nil && n > 0
}

func pdfText(ctx context.Context, ra io.ReaderAt, size int64) Result {
	r, err := pdf.NewReader(ra, size)
	if err != nil {
		if strings.Contains(err.Error(), "encrypt") || strings.Contains(err.Error(), "password") {
			return none("the PDF is encrypted")
		}
		return none("the PDF could not be read (damaged or unusual)")
	}
	pages := r.NumPage()
	if pages <= 0 {
		return none("the PDF has no pages")
	}
	var c capped
	found := false
	for i := 1; i <= pages && !c.full(); i++ {
		if ctx.Err() != nil {
			return none("extraction took longer than " + Timeout.String())
		}
		text, err := r.Page(i).GetPlainText(nil)
		if err != nil {
			continue // one unreadable page does not lose the others
		}
		text = strings.TrimSpace(strings.ReplaceAll(text, "\r", "\n"))
		if text != "" {
			found = true
		}
		if i > 1 {
			c.write("\n\n")
		}
		c.write(PageMark(i) + "\n" + text)
	}
	if !found {
		return none("the PDF has no text layer (a scan?)")
	}
	return c.result("the PDF has no text layer (a scan?)")
}
