package answer

// Stored text a read returns as it is (a note, a range of its lines, a
// doc's text) is framed by two marker lines of Veratheon's own, so the
// boundary between the answer and the content cannot be mistaken: a bot
// doing a replace could paste a read's header and footer back as content.
// note refuses a write whose text carries a marker line, or begins with a
// read's header line, for the same reason: the wrapper is never content.
const FenceMark = "═══"

// Fence frames text. kind is "note" or "doc". Which lines are shown is
// said above the frame, on the read's "showing lines" line.
func Fence(kind, text string) string {
	open := FenceMark + " " + kind + " text, as stored (the " + FenceMark + " lines are not part of it) " + FenceMark
	return open + "\n" + text + "\n" + FenceMark + " end of " + kind + " text " + FenceMark
}
