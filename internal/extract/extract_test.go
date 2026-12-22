package extract_test

import (
	"bytes"
	"context"
	"io"
	"strings"
	"testing"

	"github.com/rafritts/veratheon-tyrant/internal/extract"
	"github.com/rafritts/veratheon-tyrant/internal/extract/extracttest"
)

// stream hides that a reader is in memory, to take the spooling path.
type stream struct{ io.Reader }

func TestExtract(t *testing.T) {
	pdf := extracttest.PDF([][]string{{"Quarterly report", "Revenue rose (a lot)"}, {"Second page"}})
	docx := extracttest.Docx([]extracttest.Paragraph{{Text: "Résumé", Heading: 1}, {Text: "Ten years of filing."}, {Text: "Skills", Heading: 2}, {Text: "Go & SQL"}})
	big := strings.Repeat("x", extract.MaxText+10)
	for _, c := range []struct {
		name, typ string
		data      []byte
		ok        bool
		want      string // text, or the note when not ok
		note      string
	}{
		{"markdown", "text/markdown", []byte("# Title\r\n\r\nbody\n"), true, "# Title\n\nbody", ""},
		{"csv", "text/csv; charset=utf-8", []byte("a,b\n1,2\n"), true, "a,b\n1,2", ""},
		{"json", "application/json", []byte(`{"a":1}`), true, `{"a":1}`, ""},
		{"long text is cut", "text/plain", []byte(big), true, big[:extract.MaxText], "cut at 1 MB of text"},
		{"binary posing as text", "text/plain", []byte{0xff, 0xfe, 0, 1}, false, "the file is not UTF-8 text", ""},
		{"empty text", "text/plain", []byte(" \n "), false, "the file holds no text", ""},
		{"pdf", "application/pdf", pdf, true, "[page 1]\nQuarterly report\nRevenue rose (a lot)\n\n[page 2]\nSecond page", ""},
		{"docx", extract.TypeDocx, docx, true, "# Résumé\nTen years of filing.\n## Skills\nGo & SQL", ""},
		{"damaged pdf", "application/pdf", []byte("%PDF-1.4 nothing else"), false, "the PDF could not be read (damaged or unusual)", ""},
		{"not a zip", extract.TypeDocx, []byte("plain words"), false, "the docx could not be read (not a zip file)", ""},
		{"image", "image/png", []byte{0x89, 'P', 'N', 'G'}, false, "no text is extracted from image/png files", ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			for _, r := range []io.Reader{bytes.NewReader(c.data), stream{bytes.NewReader(c.data)}} {
				got := extract.Extract(context.Background(), r, int64(len(c.data)), c.typ)
				if got.OK != c.ok {
					t.Fatalf("ok %v, want %v (note %q)", got.OK, c.ok, got.Note)
				}
				if c.ok && (got.Text != c.want || got.Note != c.note) {
					t.Fatalf("text %q note %q, want %q %q", clip(got.Text), got.Note, clip(c.want), c.note)
				}
				if !c.ok && got.Note != c.want {
					t.Fatalf("note %q, want %q", got.Note, c.want)
				}
			}
		})
	}
}

func TestOverTheInputCap(t *testing.T) {
	got := extract.Extract(context.Background(), strings.NewReader(""), extract.MaxInput+1, "application/pdf")
	if got.OK || got.Note != "the file is over 32 MB, the largest PDF or docx read for text (see enter op=guide topic=limits)" {
		t.Fatalf("%+v", got)
	}
}

func TestPageMark(t *testing.T) {
	if n, ok := extract.IsPageMark(extract.PageMark(12)); !ok || n != 12 {
		t.Fatal("a page mark reads back")
	}
	if _, ok := extract.IsPageMark("[page x]"); ok {
		t.Fatal("not a page mark")
	}
}

func clip(s string) string {
	if len(s) > 80 {
		return s[:80] + "…"
	}
	return s
}
