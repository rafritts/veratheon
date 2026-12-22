package record

import "strings"

// Choosing the path before the file is opened.
//
// A call goes down the read path (a read-only connection, no checkout) or
// the write path (a checkout of the whole file), and the door must know
// which before anything is opened. So the choice is made from the text, and
// it is conservative: a statement goes down the read path only when its
// first word is SELECT or VALUES, when it is a WITH whose top level names
// no INSERT, UPDATE, DELETE or REPLACE, or when it is a PRAGMA that sets
// nothing. Everything else, including what merely looks unusual, takes the
// write path, where a statement that turns out only to read is still
// answered as a read. The cost of a wrong guess that way is one checkout.
//
// The other way round is never allowed to happen silently: on the read
// path the caller's Access answers no to every write, create, alter and
// drop, so the authorizer refuses such a statement while SQLite prepares
// it, before a single row is touched, and the call is refused as a defect
// in Veratheon. The read connection is also opened read-only.

// reads reports whether the statement can be sent down the read path.
func (s statement) reads() bool {
	if len(s.toks) == 0 {
		return false
	}
	switch s.toks[0].upper() {
	case "SELECT", "VALUES":
		return true
	case "WITH":
		for _, t := range s.toks {
			if t.depth == 0 && writeWord(t.upper()) {
				return false
			}
		}
		return true
	case "PRAGMA":
		for _, t := range s.toks {
			if t.kind == tkPunct && t.text == "=" {
				return false
			}
		}
		return true
	}
	return false
}

func writeWord(w string) bool {
	switch w {
	case "INSERT", "UPDATE", "DELETE", "REPLACE":
		return true
	}
	return false
}

// main is the statement's leading verb in upper case: INSERT, UPDATE,
// DELETE, SELECT, CREATE, …, looking past a WITH clause. A name right after
// WITH, RECURSIVE or a comma at the top level is a table expression's name,
// never the verb, even when it is spelt like one.
func (s statement) main() (string, int) {
	if len(s.toks) == 0 {
		return "", -1
	}
	if s.toks[0].upper() != "WITH" {
		return s.toks[0].upper(), 0
	}
	skipNext := true
	for i, t := range s.toks[1:] {
		if t.depth != 0 {
			continue
		}
		w := t.upper()
		if skipNext {
			skipNext = w == "RECURSIVE"
			continue
		}
		if t.kind == tkPunct && t.text == "," {
			skipNext = true
			continue
		}
		switch w {
		case "SELECT", "VALUES", "INSERT", "UPDATE", "DELETE", "REPLACE":
			return w, i + 1
		}
	}
	return "WITH", 0
}

// unbounded reports whether the statement is an UPDATE or DELETE with no
// WHERE of its own: one of the things that make a statement risky.
func (s statement) unbounded() bool {
	verb, at := s.main()
	if verb != "UPDATE" && verb != "DELETE" {
		return false
	}
	for _, t := range s.toks[at:] {
		if t.depth == 0 && t.upper() == "WHERE" {
			return false
		}
	}
	return true
}

// shapes reports whether the statement can change the shape of the
// workspace, so that the shape is read before and after it.
func (s statement) shapes() bool {
	if len(s.toks) == 0 {
		return false
	}
	switch s.toks[0].upper() {
	case "CREATE", "ALTER", "DROP":
		return true
	}
	return false
}

// balanced reports whether the statement's parentheses close, which it
// needs before it can be put inside a query of ours. One that does not is
// run alone, where SQLite reports the mistake.
func (s statement) balanced() bool {
	depth := 0
	for _, t := range s.toks {
		if t.kind == tkPunct {
			switch t.text {
			case "(":
				depth++
			case ")":
				depth--
				if depth < 0 {
					return false
				}
			}
		}
		if t.kind == tkSemi {
			return false
		}
	}
	return depth == 0
}

// subject is a best guess at the table a statement is about, for the audit
// trail: the name after FROM, INTO, UPDATE or TABLE. Names are not content.
func subject(stmts []statement) string {
	for _, s := range stmts {
		for i, t := range s.toks {
			switch t.upper() {
			case "FROM", "INTO", "UPDATE", "TABLE":
				if i+1 < len(s.toks) {
					n := s.toks[i+1]
					if n.kind == tkWord || n.kind == tkQuoted {
						return unquote(n.text)
					}
				}
			}
		}
	}
	return ""
}

// unquote strips SQL name quoting.
func unquote(name string) string {
	if len(name) >= 2 {
		switch name[0] {
		case '"', '`':
			if name[len(name)-1] == name[0] {
				q := string(name[0])
				inner := name[1 : len(name)-1]
				return strings.ReplaceAll(inner, q+q, q)
			}
		case '[':
			if name[len(name)-1] == ']' {
				return name[1 : len(name)-1]
			}
		}
	}
	return name
}
