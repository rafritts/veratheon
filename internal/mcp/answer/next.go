package answer

import "strings"

// LookAt is the look call for a folder or path; the whole workspace for "".
func LookAt(target string) Call {
	if target == "" {
		return C("look", "")
	}
	return C("look", "", "at", target)
}

// FindFor is the find call offered for a name that is nothing: its last
// segment without a file's extension, which is the part a bot remembers.
func FindFor(path string) Call {
	last := strings.TrimSuffix(path, "/")
	last = last[strings.LastIndex(last, "/")+1:]
	if i := strings.LastIndex(last, "."); i > 0 {
		last = last[:i]
	}
	return C("find", "", "q", last)
}
