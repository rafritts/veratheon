package extract

import (
	"archive/zip"
	"context"
	"encoding/xml"
	"io"
	"strconv"
	"strings"
)

// maxDocumentXML bounds how much of word/document.xml is read, whatever
// the zip claims, so a small file that inflates hugely cannot run away.
const maxDocumentXML = 64 << 20

// docxText reads the paragraphs of word/document.xml. A paragraph styled
// HeadingN comes out as a Markdown heading, so a long docx is read by its
// outline like a note.
func docxText(ctx context.Context, ra io.ReaderAt, size int64) Result {
	z, err := zip.NewReader(ra, size)
	if err != nil {
		return none("the docx could not be read (not a zip file)")
	}
	var doc *zip.File
	for _, f := range z.File {
		if f.Name == "word/document.xml" {
			doc = f
			break
		}
	}
	if doc == nil {
		return none("the docx has no word/document.xml")
	}
	rc, err := doc.Open()
	if err != nil {
		return none("the docx could not be read (damaged or unusual)")
	}
	defer rc.Close()

	dec := xml.NewDecoder(io.LimitReader(rc, maxDocumentXML))
	var c capped
	var para strings.Builder
	heading, inText, paras, tokens := 0, false, 0, 0
	for !c.full() {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			if paras == 0 {
				return none("the docx could not be read (damaged or unusual)")
			}
			break // keep what was read before the damage
		}
		if tokens++; tokens%4096 == 0 && ctx.Err() != nil {
			return none("extraction took longer than " + Timeout.String())
		}
		switch t := tok.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "p":
				para.Reset()
				heading = 0
			case "pStyle":
				heading = headingLevel(attr(t, "val"))
			case "t":
				inText = true
			case "tab":
				para.WriteByte('\t')
			case "br", "cr":
				para.WriteByte('\n')
			}
		case xml.EndElement:
			switch t.Name.Local {
			case "t":
				inText = false
			case "p":
				line := strings.TrimRight(para.String(), " ")
				if heading > 0 && strings.TrimSpace(line) != "" {
					line = strings.Repeat("#", heading) + " " + strings.TrimSpace(line)
				}
				if paras > 0 {
					c.write("\n")
				}
				c.write(line)
				paras++
			}
		case xml.CharData:
			if inText {
				rem := MaxText - c.b.Len() - para.Len() + 1
				if rem > 0 {
					if len(t) > rem {
						para.Write(t[:rem])
					} else {
						para.Write(t)
					}
				}
			}
		}
	}
	return c.result("the docx holds no text")
}

func attr(e xml.StartElement, local string) string {
	for _, a := range e.Attr {
		if a.Name.Local == local {
			return a.Value
		}
	}
	return ""
}

// headingLevel reads Word's built-in heading styles, Heading1 to Heading6
// (and Title as a top heading); 0 for anything else.
func headingLevel(style string) int {
	if style == "Title" {
		return 1
	}
	n, err := strconv.Atoi(strings.TrimPrefix(style, "Heading"))
	if err != nil || !strings.HasPrefix(style, "Heading") || n < 1 {
		return 0
	}
	return min(n, 6)
}
