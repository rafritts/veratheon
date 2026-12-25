// Package extract reads the text out of a doc's bytes, so an agent can read
// and search a doc without downloading and parsing it.
//
// Plain text, Markdown, CSV and JSON are taken as they are. PDF is read
// with github.com/ledongthuc/pdf (BSD-3-Clause, pure Go); docx is a zip of
// XML and is read here with the standard library. Nothing runs another
// process and nothing needs cgo.
//
// Extraction never fails a filing. It reads at most MaxInput bytes, keeps
// at most MaxText bytes of text and gives up after Timeout; whatever stops
// it, the Result says why in words a bot can read.
package extract

import (
	"context"
	"io"
	"mime"
	"strconv"
	"strings"
	"time"

	"github.com/rafritts/veratheon/internal/limits"
)

// The caps on one extraction, stated on the limits page.
const (
	MaxInput = limits.ExtractInputBytes // bytes of a PDF or docx read; a larger file is not extracted
	MaxText  = limits.ExtractTextBytes  // bytes of text kept; the rest is cut
	Timeout  = limits.ExtractSeconds * time.Second
)

// Media types the service names docs with.
const (
	TypePDF      = "application/pdf"
	TypeDocx     = "application/vnd.openxmlformats-officedocument.wordprocessingml.document"
	TypeMarkdown = "text/markdown"
	TypeCSV      = "text/csv"
	TypeJSON     = "application/json"
	TypeText     = "text/plain"
)

// Result is what extraction found. When OK, Text holds the text and Note
// is "" or says it was cut. When not OK, Note says why there is no text:
// "PDF has no text layer (a scan?)".
type Result struct {
	Text string
	OK   bool
	Note string
}

func none(why string) Result { return Result{Note: why} }

// Kind says how a media type is read: "text", "pdf", "docx", or "" for a
// type whose text is not extracted.
func Kind(typ string) string {
	mt, _, err := mime.ParseMediaType(typ)
	if err != nil {
		mt = strings.ToLower(strings.TrimSpace(typ))
	}
	switch {
	case mt == TypePDF:
		return "pdf"
	case mt == TypeDocx:
		return "docx"
	case strings.HasPrefix(mt, "text/"), mt == TypeJSON, strings.HasSuffix(mt, "+json"):
		return "text"
	}
	return ""
}

// Extract reads the text of size bytes of type typ from r. It reads r at
// most once and never past MaxInput; ctx bounds it as well as Timeout.
func Extract(ctx context.Context, r io.Reader, size int64, typ string) Result {
	ctx, cancel := context.WithTimeout(ctx, Timeout)
	defer cancel()
	switch Kind(typ) {
	case "text":
		return plain(r)
	case "pdf":
		return structured(ctx, r, size, "PDF", pdfText)
	case "docx":
		return structured(ctx, r, size, "docx", docxText)
	}
	return none("no text is extracted from " + typeName(typ) + " files")
}

// structured runs a reader that needs random access (PDF, docx) over the
// bytes, spooled to disk unless they are already in memory, and gives up
// at the deadline. A reader stopped by the deadline notices between pages
// or parts and stops on its own.
func structured(ctx context.Context, r io.Reader, size int64, what string, read func(ctx context.Context, ra io.ReaderAt, size int64) Result) Result {
	if size > MaxInput {
		return none("the file is over " + mb(MaxInput) + ", the largest PDF or docx read for text (see enter op=guide topic=limits)")
	}
	ra, done, err := readerAt(r, size)
	if err != nil {
		return none("the bytes could not be read for extraction")
	}
	cra := &ctxReaderAt{ctx: ctx, ra: ra}
	out := make(chan Result, 1)
	go func() {
		defer done()
		defer func() {
			if p := recover(); p != nil {
				out <- none("the " + what + " could not be read (damaged or unusual)")
			}
		}()
		out <- read(ctx, cra, size)
	}()
	select {
	case res := <-out:
		return res
	case <-ctx.Done():
		return none("extraction took longer than " + Timeout.String())
	}
}

type ctxReaderAt struct {
	ctx context.Context
	ra  io.ReaderAt
}

func (c *ctxReaderAt) ReadAt(p []byte, off int64) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.ra.ReadAt(p, off)
}

func typeName(typ string) string {
	if typ == "" {
		return "untyped"
	}
	return typ
}

func mb(n int) string { return strconv.Itoa(n>>20) + " MB" }
