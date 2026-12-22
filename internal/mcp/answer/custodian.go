package answer

import "strings"

// Custodian is who answers for a place, said the same way in every answer
// (look, where: lines, refusals, library, watch, desk, briefings): it was
// once worded three ways, one of them naming a librarian that did not
// exist. named is the custodian a custody row names, "" when none does;
// caller is the bot reading the answer; librarian and chief are the
// holders of those ranks, "" when there is none. When nobody is named,
// whoever stands in is named, with why in a few words.
func Custodian(named, caller, librarian, chief string) string {
	you := func(name string) bool { return name != "" && strings.EqualFold(name, caller) }
	switch {
	case named != "":
		if you(named) {
			return "you"
		}
		return named
	case librarian != "":
		return standIn(you(librarian), "librarian", librarian, "")
	case chief != "":
		return standIn(you(chief), "Chief of Staff", chief, ", as there is no librarian")
	}
	return "the human (there is no librarian or Chief of Staff)"
}

// standIn is a rank holder answering for what names nobody: "keeper (the
// librarian)", "you (the Chief of Staff, as there is no librarian)", or
// "the librarian" alone when the holder is named after its rank.
func standIn(isCaller bool, title, name, why string) string {
	switch {
	case isCaller:
		return "you (the " + title + why + ")"
	case !strings.HasPrefix(Titled(title, name, ""), "the "+title+","):
		if why == "" {
			return "the " + title
		}
		return "the " + title + " (" + strings.TrimPrefix(why, ", ") + ")"
	}
	return name + " (the " + title + why + ")"
}
