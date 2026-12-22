package rules

import (
	"path"
	"slices"
	"strconv"
	"strings"
)

// checkOne checks one Rule that applies. Every broken result says what is
// wrong and what would satisfy it.
func checkOne(r Rule, it Item) Result {
	res := Result{Rule: r, State: Holds}
	broke := func(wrong string, fix Fix) Result {
		res.State, res.Wrong, res.Fix = Broken, wrong, fix
		return res
	}
	p := r.Params
	switch r.Kind {
	case Accepts:
		if !slices.Contains(p.Kinds, it.Kind) {
			return broke("this place takes only "+plural(strings.Join(p.Kinds, " and "))+", and this is a "+it.Kind+".",
				Fix{Text: "file it in another folder.", Arg: FixPath, Value: "<another folder>/" + base(it.Path)})
		}
	case Name:
		if name := base(it.Path); !match(p.Pattern, name) {
			return broke("the name "+name+" does not match "+p.Pattern+".",
				Fix{Text: "give it a name that matches " + p.Pattern + ".", Arg: FixPath, Value: folder(it.Path) + "<a name matching " + p.Pattern + ">"})
		}
	case Title:
		word := titleWord(it.Kind)
		switch {
		case strings.TrimSpace(it.Title) == "":
			return broke("the "+it.Kind+" has no "+word+".", titleFix(word, p.Pattern))
		case p.Pattern != "" && !match(p.Pattern, it.Title):
			return broke("the "+word+" "+strconv.Quote(clip(it.Title, 80))+" does not match "+p.Pattern+".", titleFix(word, p.Pattern))
		}
	case Sources:
		if it.Sources < p.Count {
			has := "has no declared sources"
			if it.Sources > 0 {
				has = "has " + count(it.Sources, "declared source")
			}
			return broke("this "+it.Kind+" "+has+"; the Rule needs at least "+count(p.Count, "source")+".",
				Fix{Text: "declare what it was made from with sources: paths, references or plain text.", Arg: FixSources, Value: "<what this was made from>"})
		}
	case Headings:
		var missing []string
		for _, h := range p.Headings {
			if !hasHeading(it.Headings, h) {
				missing = append(missing, h)
			}
		}
		if len(missing) > 0 {
			return broke("the text has no heading "+quoteAll(missing)+".",
				Fix{Text: "add the heading" + pluralS(len(missing)) + " " + headingLines(missing) + " to the text.", Arg: FixBody, Value: "…"})
		}
	case MaxSize:
		if len(it.Body) > p.Bytes {
			return broke("the text is "+itoa(len(it.Body))+" bytes; the Rule allows at most "+itoa(p.Bytes)+".",
				Fix{Text: "shorten the text by at least " + itoa(len(it.Body)-p.Bytes) + " bytes, or split it into more notes.", Arg: FixBody, Value: "…"})
		}
	case Contains:
		if !strings.Contains(it.Body, p.Text) {
			return broke("the text does not contain "+quote(p.Text)+".",
				Fix{Text: "include " + quote(p.Text) + " in the text, exactly as written.", Arg: FixBody, Value: "…"})
		}
	case Excludes:
		if n := strings.Count(it.Body, p.Text); n > 0 {
			return broke("the text contains "+quote(p.Text)+" "+times(n)+" (first at line "+itoa(lineOf(it.Body, p.Text))+").",
				Fix{Text: "take " + quote(p.Text) + " out of the text.", Arg: FixBody, Value: "…"})
		}
	case RefsResolve:
		var bad []string
		for _, ref := range it.Refs {
			if !ref.Exists {
				s := ref.Text
				if ref.Nearest != "" {
					s += " (nearest: " + ref.Nearest + ")"
				}
				bad = append(bad, s)
			}
		}
		if len(bad) > 0 {
			shown := bad
			if len(shown) > 3 {
				shown = append(shown[:3:3], itoa(len(bad)-3)+" more")
			}
			return broke(count(len(bad), "reference")+" name"+verbS(len(bad))+" nothing: "+strings.Join(shown, ", ")+".",
				Fix{Text: "correct or remove the references that name nothing.", Arg: FixBody, Value: "…"})
		}
	}
	return res
}

// titleWord is what a title Rule reads on an item of this kind: a note's
// title, a doc's description.
func titleWord(kind string) string {
	if kind == "doc" {
		return "description"
	}
	return "title"
}

func titleFix(word, pattern string) Fix {
	if pattern == "" {
		return Fix{Text: "give it a " + word + ".", Arg: FixTitle, Value: "<a " + word + ">"}
	}
	return Fix{Text: "give it a " + word + " that matches " + pattern + ".", Arg: FixTitle, Value: "<a " + word + " matching " + pattern + ">"}
}

// match is a glob match where * also crosses "/", so a title pattern
// reads the way a bot expects.
func match(pattern, s string) bool {
	const sep = "\x1f"
	ok, err := path.Match(strings.ReplaceAll(pattern, "/", sep), strings.ReplaceAll(s, "/", sep))
	return err == nil && ok
}

func hasHeading(have []string, want string) bool {
	for _, h := range have {
		if strings.EqualFold(strings.TrimSpace(h), want) {
			return true
		}
	}
	return false
}

func headingLines(hs []string) string {
	parts := make([]string, len(hs))
	for i, h := range hs {
		parts[i] = quote("## " + h)
	}
	return strings.Join(parts, ", ")
}

func lineOf(body, text string) int {
	return strings.Count(body[:strings.Index(body, text)], "\n") + 1
}

func base(p string) string   { return p[strings.LastIndex(p, "/")+1:] }
func folder(p string) string { return p[:strings.LastIndex(p, "/")+1] }

func times(n int) string {
	if n == 1 {
		return "once"
	}
	return itoa(n) + " times"
}
