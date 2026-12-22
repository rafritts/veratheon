package record

import "strings"

// The bot's text is split into statements the way SQLite itself decides
// where a statement ends: the state machine of sqlite3_complete, run over
// SQLite's token classes. A semicolon inside a string, a quoted name, a
// comment or a trigger body does not end a statement. No regex, no parser
// of our own beyond the tokenizer: what each statement means is left to
// SQLite and to the authorizer.

type tokKind int

const (
	tkWord   tokKind = iota // an unquoted name or keyword
	tkQuoted                // "name", [name] or `name`
	tkString                // 'text'
	tkNumber
	tkPunct
	tkSemi
)

type token struct {
	kind  tokKind
	text  string // as written
	start int    // byte offset in the statement's text
	depth int    // parentheses open before this token
}

// upper is the token's keyword form, "" for anything that cannot be one.
func (t token) upper() string {
	if t.kind != tkWord {
		return ""
	}
	return strings.ToUpper(t.text)
}

// tokenize splits s into tokens, dropping whitespace and comments. An
// unterminated string, name or comment runs to the end of s.
func tokenize(s string) []token {
	var out []token
	depth := 0
	for i := 0; i < len(s); {
		c := s[i]
		start := i
		kind := tkPunct
		switch {
		case c == ' ' || c == '\t' || c == '\n' || c == '\f' || c == '\r':
			i++
			continue
		case c == '-' && i+1 < len(s) && s[i+1] == '-':
			for i < len(s) && s[i] != '\n' {
				i++
			}
			continue
		case c == '/' && i+1 < len(s) && s[i+1] == '*':
			end := strings.Index(s[i+2:], "*/")
			if end < 0 {
				i = len(s)
			} else {
				i += 2 + end + 2
			}
			continue
		case c == '\'' || c == '"' || c == '`':
			i = quoted(s, i, c)
			kind = tkString
			if c != '\'' {
				kind = tkQuoted
			}
		case c == '[':
			end := strings.IndexByte(s[i:], ']')
			if end < 0 {
				i = len(s)
			} else {
				i += end + 1
			}
			kind = tkQuoted
		case c == ';':
			i++
			kind = tkSemi
		case c >= '0' && c <= '9' || c == '.' && i+1 < len(s) && s[i+1] >= '0' && s[i+1] <= '9':
			for i < len(s) && (idChar(s[i]) || s[i] == '.') {
				i++
			}
			kind = tkNumber
		case idChar(c):
			for i < len(s) && idChar(s[i]) {
				i++
			}
			kind = tkWord
		default:
			i++
		}
		t := token{kind: kind, text: s[start:i], start: start, depth: depth}
		if kind == tkPunct {
			switch c {
			case '(':
				depth++
			case ')':
				depth--
				t.depth = depth
			}
		}
		out = append(out, t)
	}
	return out
}

// quoted returns the offset just past the string or name opened by q at
// i. A doubled quote is part of it.
func quoted(s string, i int, q byte) int {
	for j := i + 1; j < len(s); j++ {
		if s[j] == q {
			if j+1 < len(s) && s[j+1] == q {
				j++
				continue
			}
			return j + 1
		}
	}
	return len(s)
}

// idChar is SQLite's IdChar: letters, digits, _ and $, and every byte of a
// non-ASCII character.
func idChar(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_' || c == '$' || c >= 0x80
}

// The token classes and transitions of sqlite3_complete (complete.c).
const (
	clSemi = iota
	clWS
	clOther
	clExplain
	clCreate
	clTemp
	clTrigger
	clEnd
)

var completeTrans = [8][8]uint8{
	/* 0 INVALID */ {1, 0, 2, 3, 4, 2, 2, 2},
	/* 1   START */ {1, 1, 2, 3, 4, 2, 2, 2},
	/* 2  NORMAL */ {1, 2, 2, 2, 2, 2, 2, 2},
	/* 3 EXPLAIN */ {1, 3, 3, 2, 4, 2, 2, 2},
	/* 4  CREATE */ {1, 4, 2, 2, 2, 4, 5, 2},
	/* 5 TRIGGER */ {6, 5, 5, 5, 5, 5, 5, 5},
	/* 6    SEMI */ {6, 6, 5, 5, 5, 5, 5, 7},
	/* 7     END */ {1, 7, 5, 5, 5, 5, 5, 5},
}

func class(t token) int {
	if t.kind == tkSemi {
		return clSemi
	}
	switch t.upper() {
	case "EXPLAIN":
		return clExplain
	case "CREATE":
		return clCreate
	case "TEMP", "TEMPORARY":
		return clTemp
	case "TRIGGER":
		return clTrigger
	case "END":
		return clEnd
	}
	return clOther
}

// statement is one statement of the bot's text.
type statement struct {
	text string  // without its ending semicolon, trimmed
	toks []token // offsets relative to text
	// run, when set, is what is executed in place of text: text with the
	// catalogue the caller may see put in place of SQLite's own.
	run string
}

// exec is the text to execute; text stays what the bot sent, for answers.
func (st statement) exec() string {
	if st.run != "" {
		return st.run
	}
	return st.text
}

// split cuts s into statements. Empty statements (";;") are dropped. The
// last statement needs no semicolon, as with sqlite3_prepare.
func split(s string) []statement {
	toks := tokenize(s)
	var out []statement
	state := uint8(0)
	from := 0 // index of the first token of the current statement
	cut := func(to int, end int) {
		if to > from {
			first := toks[from].start
			out = append(out, newStatement(s[first:end]))
		}
	}
	for i, t := range toks {
		state = completeTrans[state][class(t)]
		if t.kind == tkSemi && state == 1 {
			cut(i, t.start)
			from = i + 1
		}
	}
	if from < len(toks) {
		cut(len(toks), len(s))
	}
	return out
}

func newStatement(text string) statement {
	text = strings.TrimSpace(text)
	return statement{text: text, toks: tokenize(text)}
}
