package preview

import "strings"

func claudeScreen(lines []string) []string {
	last := -1
	for i := len(lines) - 1; i >= 0; i-- {
		if solidRuleRe.MatchString(lines[i]) {
			last = i
			break
		}
	}
	if last < 0 {
		return nil
	}
	top := -1
	for i := last - 1; i >= max(0, last-12); i-- {
		if solidRuleRe.MatchString(lines[i]) {
			top = i
			break
		}
	}
	boxed := false
	if top >= 0 {
		for _, l := range lines[top+1 : last] {
			if promptMark.MatchString(l) {
				boxed = true
				break
			}
		}
	}
	if boxed {
		return claudeConversation(lines[:top], false)
	}
	dialog := lines[last+1:]
	about := claudeConversation(lines[:last], true)
	var out []string
	if len(about) > 0 {
		out = append(out, about[len(about)-1])
	}
	var qTexts []string
	for _, l := range dialog {
		if !isRule(l) {
			if t := LineText(l, true); t != "" {
				qTexts = append(qTexts, t)
			}
		}
	}
	for i := len(qTexts) - 1; i >= 0; i-- {
		if idx := strings.LastIndexByte(qTexts[i], '?'); idx > 0 {
			return append(out, qTexts[i][:idx+1])
		}
	}
	if len(qTexts) > 0 {
		out = append(out, qTexts[0])
	}
	return out
}

type convItem struct {
	kind  string
	lines []string
}

func claudeConversation(lines []string, toolOnly bool) []string {
	var items []convItem
	for k, raw := range lines {
		if isRule(raw) || logoRe.MatchString(raw) {
			items = append(items, convItem{kind: "other"})
			continue
		}
		t := strings.TrimRight(raw, " \t")
		if m := claudeSpin.FindStringSubmatch(t); len(m) == 2 {
			items = append(items, convItem{kind: "spin", lines: []string{m[1]}})
			continue
		}
		nextRes := k+1 < len(lines) && resultRe.MatchString(lines[k+1])
		isTool := toolCallRe.MatchString(t) && (strings.HasPrefix(t, "⏺") || len(items) == 0 || items[len(items)-1].kind != "reply" || nextRes)
		switch {
		case strings.HasPrefix(t, "❯ "):
			items = append(items, convItem{kind: "user", lines: []string{strings.TrimSpace(strings.TrimPrefix(t, "❯ "))}})
		case strings.HasPrefix(t, "> "):
			items = append(items, convItem{kind: "user", lines: []string{strings.TrimSpace(strings.TrimPrefix(t, "> "))}})
		case isTool:
			m := toolCallRe.FindStringSubmatch(t)
			items = append(items, convItem{kind: "tool", lines: []string{m[1]}})
		case strings.HasPrefix(t, "⏺ "):
			items = append(items, convItem{kind: "reply", lines: []string{strings.TrimPrefix(t, "⏺ ")}})
		case t != "" && t[0] != ' ' && t[0] != '\t':
			items = append(items, convItem{kind: "other", lines: []string{t}})
		case len(items) > 0:
			items[len(items)-1].lines = append(items[len(items)-1].lines, t)
		}
	}
	i := len(items) - 1
	for i >= 0 && items[i].kind == "other" {
		hasText := false
		for _, l := range items[i].lines {
			if LineText(l, true) != "" {
				hasText = true
				break
			}
		}
		if hasText {
			break
		}
		i--
	}
	var spin *convItem
	end := i + 1
	if i >= 0 && items[i].kind == "spin" {
		spin = &items[i]
		end = i
	}
	var on *convItem
	for j := end - 1; j >= 0; j-- {
		it := &items[j]
		if it.kind == "tool" || (it.kind == "reply" && !toolOnly) {
			on = it
			break
		}
		if it.kind == "user" {
			if !toolOnly {
				on = it
			}
			break
		}
	}
	var out []string
	if on != nil {
		var txt string
		if on.kind == "reply" {
			txt = lastParagraph(on.lines)
		} else {
			head, _, _ := strings.Cut(on.lines[0], "⎿")
			txt = LineText(head, false)
		}
		if txt != "" {
			out = append(out, txt)
		}
	}
	if spin != nil && !toolOnly {
		if s := LineText(spin.lines[0], true); s != "" {
			out = append(out, s)
		}
	}
	return out
}

func lastParagraph(lines []string) string {
	paras := [][]string{{}}
	inResult := false
	for _, l := range lines {
		if strings.TrimSpace(l) == "" {
			inResult = false
			if len(paras[len(paras)-1]) > 0 {
				paras = append(paras, nil)
			}
			continue
		}
		if resultRe.MatchString(l) {
			inResult = true
			if len(paras[len(paras)-1]) > 0 {
				paras = append(paras, nil)
			}
			continue
		}
		if !inResult {
			paras[len(paras)-1] = append(paras[len(paras)-1], strings.TrimSpace(l))
		}
	}
	for p := len(paras) - 1; p >= 0; p-- {
		if t := LineText(strings.Join(paras[p], " "), false); t != "" {
			return t
		}
	}
	return ""
}
