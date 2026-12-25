package unified

import (
	"context"
	"fmt"
	"net/url"
	"strings"
	"time"
	"unicode"

	"github.com/rafritts/veratheon/internal/mux/agenthub"
	"github.com/rafritts/veratheon/internal/obs"
)

const notifyHelp = `notify — non-blocking signals to the owner.
Ops:
  attention — flag the session row & tab title (text, clear?=false, session?)
  toast     — show a brief banner on the owner's device (text, session?, device?)
  link      — offer a tap-to-open http(s) url, tap-to-copy text, or workspace #ref (url? | copy? | ref?, label?, session?, device?)`

const askHelp = `ask — blocking tap questions answered by the owner on their device.
Ops:
  choice  — ask a 2–4 option tap question (question, options=[...], session?)
  confirm — ask a yes/no confirmation (question, yes?="Yes", no?="No", session?)
  answer  — wait up to 110s for the owner's answer (id, wait?=25)
  cancel  — withdraw an unanswered question (id)`

func cleanURL(v string) (string, string, bool) {
	if len(v) == 0 || len(v) > 2000 {
		return "", "", false
	}
	for _, r := range v {
		if unicode.IsSpace(r) || unicode.Is(unicode.Cc, r) || unicode.Is(unicode.Cf, r) {
			return "", "", false
		}
	}
	u, err := url.Parse(v)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", "", false
	}
	return u.String(), u.Host, true
}

func (s *Server) handleNotify(ctx context.Context, c Caller, op string, args map[string]any) (string, bool, error) {
	if op == "help" || op == "" {
		return notifyHelp, false, nil
	}
	if err := s.requireAgentControl(); err != nil {
		return "", false, err
	}
	list, err := s.listSessionsWithKeys(ctx)
	if err != nil {
		return "", false, err
	}
	own, ownErr := s.callerSession(ctx, c, list)
	who := whoLabel(c, own)
	ownName := ""
	if own != nil {
		ownName = own.Name
	}
	s.app.Hub().NoteCaller(who, ownName)

	switch op {
	case "attention":
		sess, err := targetSession(args, list, own, ownErr)
		if err != nil {
			return "", false, err
		}
		if clearFlag, _ := args["clear"].(bool); clearFlag {
			had := s.app.Attention().ClearAgent(sess.ID)
			s.app.Hub().Note(who, sess.Name, "withdrew its attention flag")
			msg := "There was no flag from an agent on this session."
			if had {
				msg = "Withdrew the attention flag."
			}
			return s.withFreshStatus(ctx, msg, own, sess, c), true, nil
		}
		rawText := strArg(args, "text")
		if rawText == "" {
			return "", false, obs.E(obs.BadRequest, `notify op=attention needs text (or clear=true). Example: notify op=attention text="Tests pass; ready for review"`, nil)
		}
		text, ok := agenthub.CleanText(rawText, 200, false)
		if !ok || text == "" {
			return "", false, obs.E(obs.BadRequest, "text is one line of at most 200 characters.", nil)
		}
		flagged := s.app.Attention().FlagAgent(sess.ID, text)
		s.app.Hub().Note(who, sess.Name, "flagged the session for attention")
		msg := fmt.Sprintf("The owner is looking at %s right now, so it was not flagged. To tell them something there: notify op=toast text=\"...\"", sess.Name)
		if flagged {
			msg = fmt.Sprintf("Flagged %s as wanting the owner: its row is marked and the tab title flashes.", sess.Name)
		}
		return s.withFreshStatus(ctx, msg, own, sess, c), true, nil

	case "toast", "link":
		sess, _ := targetSession(args, list, own, ownErr)
		sid := ""
		sessName := ""
		if sess != nil {
			sid = sess.ID
			sessName = sess.Name
		}
		v, err := s.pickDevice(sid, strArg(args, "device"), "host", list)
		if err != nil {
			return "", false, err
		}
		if v == nil {
			return "", false, obs.E(obs.Conflict, `No device is open on this host. Flag the session instead, so the owner sees it when they come: notify op=attention text="..."`, nil)
		}
		if op == "toast" {
			rawText := strArg(args, "text")
			if rawText == "" {
				return "", false, obs.E(obs.BadRequest, `notify op=toast needs text. Example: notify op=toast text="Build finished"`, nil)
			}
			text, ok := agenthub.CleanText(rawText, 200, false)
			if !ok || text == "" {
				return "", false, obs.E(obs.BadRequest, "text is one line of at most 200 characters.", nil)
			}
			if _, err := s.onDevice(ctx, v, "toast", map[string]any{"text": text}, byMap(who, text)); err != nil {
				return "", false, err
			}
			s.app.Hub().Note(who, sessName, "showed a message on "+v.Name)
			return s.withFreshStatus(ctx, "Showed the message on "+v.Name+".", own, sess, c), true, nil
		}

		// op == "link"
		rawLabel := strArg(args, "label")
		label := ""
		if rawLabel != "" {
			cleaned, ok := agenthub.CleanText(rawLabel, 80, false)
			if !ok {
				return "", false, obs.E(obs.BadRequest, "label is one line of at most 80 characters.", nil)
			}
			label = cleaned
		}
		rawURL := strArg(args, "url")
		rawCopy := strArg(args, "copy")
		rawRef := strings.TrimSpace(strArg(args, "ref"))
		count := 0
		if rawURL != "" {
			count++
		}
		if rawCopy != "" {
			count++
		}
		if rawRef != "" {
			count++
		}
		if count != 1 {
			return "", false, obs.E(obs.BadRequest, `notify op=link needs exactly one of url=, copy=, or ref=. Example: notify op=link url=https://example.com/pr/12 label="The pull request"`, nil)
		}
		if rawURL != "" {
			u, host, ok := cleanURL(rawURL)
			if !ok {
				return "", false, obs.E(obs.BadRequest, "url must be an http or https address, written out in full, at most 2000 characters, with no spaces.", nil)
			}
			if _, err := s.onDevice(ctx, v, "link", map[string]any{"url": u, "label": label}, byMap(who, "offers a link")); err != nil {
				return "", false, err
			}
			s.app.Hub().Note(who, sessName, fmt.Sprintf("offered a link to %s on %s", host, v.Name))
			return s.withFreshStatus(ctx, fmt.Sprintf("Offered the link on %s; it opens only if the owner taps it.", v.Name), own, sess, c), true, nil
		}
		if rawRef != "" {
			if !c.HasWorkspace() || s.app.Engine() == nil {
				return "", false, obs.E(obs.NotFound, "No Veratheon workspace is attached to this session. Set VERATHEON_WORKSPACE=<slug> first.", nil)
			}
			previewTxt, err := s.resolveWorkspaceRef(ctx, c, rawRef)
			if err != nil {
				return "", false, err
			}
			previewTxt = trunc(previewTxt, 4000)
			if cleaned, ok := agenthub.CleanText(previewTxt, 4000, true); ok && cleaned != "" {
				previewTxt = cleaned
			}
			if label == "" {
				label = trunc(rawRef, 80)
			}
			if _, err := s.onDevice(ctx, v, "link", map[string]any{"copy": previewTxt, "label": label}, byMap(who, "offers "+rawRef)); err != nil {
				return "", false, err
			}
			s.app.Hub().Note(who, sessName, fmt.Sprintf("offered workspace ref %s on %s", rawRef, v.Name))
			return s.withFreshStatus(ctx, fmt.Sprintf("Offered workspace ref %s on %s; it is copied only if the owner taps Copy.", rawRef, v.Name), own, sess, c), true, nil
		}
		copyTxt, ok := agenthub.CleanText(rawCopy, 4000, true)
		if !ok || copyTxt == "" {
			return "", false, obs.E(obs.BadRequest, "copy is text of at most 4000 characters, with no control characters (newlines are fine).", nil)
		}
		if _, err := s.onDevice(ctx, v, "link", map[string]any{"copy": copyTxt, "label": label}, byMap(who, "offers text to copy")); err != nil {
			return "", false, err
		}
		s.app.Hub().Note(who, sessName, "offered text to copy on "+v.Name)
		return s.withFreshStatus(ctx, fmt.Sprintf("Offered the text on %s; it is copied only if the owner taps Copy.", v.Name), own, sess, c), true, nil

	default:
		return "", false, obs.E(obs.BadRequest, fmt.Sprintf("notify has no op %q. Valid ops: attention, toast, link, help.", op), nil)
	}
}

func (s *Server) handleAsk(ctx context.Context, c Caller, op string, args map[string]any) (string, bool, error) {
	if op == "help" || op == "" {
		return askHelp, false, nil
	}
	if err := s.requireAgentControl(); err != nil {
		return "", false, err
	}
	list, err := s.listSessionsWithKeys(ctx)
	if err != nil {
		return "", false, err
	}
	own, ownErr := s.callerSession(ctx, c, list)
	who := whoLabel(c, own)
	ownName := ""
	if own != nil {
		ownName = own.Name
	}
	s.app.Hub().NoteCaller(who, ownName)

	switch op {
	case "cancel":
		id := trunc(strArg(args, "id"), 40)
		if id == "" {
			return "", false, obs.E(obs.BadRequest, "ask op=cancel needs id, as returned by ask op=choice or op=confirm.", nil)
		}
		q := s.app.Hub().GetAsk(id)
		if q == nil || q.Answer != nil || !s.app.Hub().Withdraw(id) {
			return "", false, obs.E(obs.NotFound, "No open question with that id.", nil)
		}
		if len(s.app.Hub().OpenAsks(q.SID)) == 0 {
			s.app.Attention().ClearAgent(q.SID)
		}
		return s.withFreshStatus(ctx, "Withdrew the question from the owner's screen.", own, own, c), true, nil

	case "answer":
		id := trunc(strArg(args, "id"), 40)
		if id == "" {
			return "", false, obs.E(obs.BadRequest, "ask op=answer needs id, as returned by ask op=choice or op=confirm.", nil)
		}
		waitSec := 25
		if v, present, ok := intArg(args, "wait"); present {
			if !ok || v < 0 || v > 110 {
				return "", false, obs.E(obs.BadRequest, "wait is an integer from 0 to 110 seconds.", nil)
			}
			waitSec = v
		}
		a := s.app.Hub().AwaitAnswer(ctx, id, time.Duration(waitSec)*time.Second)
		if a == nil {
			return "", false, obs.E(obs.NotFound, "No question with that id: it was answered and read already, withdrawn, or never asked here.", nil)
		}
		if a.Answer == nil {
			secs := int(time.Since(a.Created).Seconds())
			return fmt.Sprintf("No answer yet (asked %d s ago). Call ask op=answer id=%s again to keep waiting, or ask op=cancel id=%s.", secs, a.ID, a.ID), false, nil
		}
		if a.Kind == "close" {
			if a.Result != "" {
				return a.Result, false, nil
			}
			return "The owner answered.", false, nil
		}
		return fmt.Sprintf("The owner answered: %s (option %d, on %s).", a.Answer.Label, a.Answer.Index+1, a.Answer.Device), false, nil

	case "choice", "confirm":
		sess, err := targetSession(args, list, own, ownErr)
		if err != nil {
			return "", false, err
		}
		rawQ := strArg(args, "question")
		if rawQ == "" {
			ex := `ask op=confirm question="Tests pass. Push?"`
			if op == "choice" {
				ex = `ask op=choice question="Which branch?" options=["main","dev"]`
			}
			return "", false, obs.E(obs.BadRequest, fmt.Sprintf("ask op=%s needs question. Example: %s", op, ex), nil)
		}
		question, ok := agenthub.CleanText(rawQ, 300, false)
		if !ok || question == "" {
			return "", false, obs.E(obs.BadRequest, "question is one line of at most 300 characters.", nil)
		}
		var options []string
		if op == "confirm" {
			yes := "Yes"
			if y := strArg(args, "yes"); y != "" {
				c, ok := agenthub.CleanText(y, 40, false)
				if !ok || c == "" {
					return "", false, obs.E(obs.BadRequest, "yes and no are button labels of at most 40 characters.", nil)
				}
				yes = c
			}
			no := "No"
			if n := strArg(args, "no"); n != "" {
				c, ok := agenthub.CleanText(n, 40, false)
				if !ok || c == "" {
					return "", false, obs.E(obs.BadRequest, "yes and no are button labels of at most 40 characters.", nil)
				}
				no = c
			}
			options = []string{yes, no}
		} else {
			rawOpts, ok := args["options"].([]any)
			if !ok || len(rawOpts) < 2 || len(rawOpts) > 4 {
				return "", false, obs.E(obs.BadRequest, `ask op=choice needs options: 2 to 4 answers. Example: ask op=choice question="Which branch?" options=["main","dev"]`, nil)
			}
			for _, o := range rawOpts {
				s, _ := o.(string)
				c, ok := agenthub.CleanText(s, 40, false)
				if !ok || c == "" {
					return "", false, obs.E(obs.BadRequest, "Each option is one line of at most 40 characters.", nil)
				}
				options = append(options, c)
			}
		}
		seen := map[string]bool{}
		for _, o := range options {
			low := strings.ToLower(o)
			if seen[low] {
				return "", false, obs.E(obs.BadRequest, "The options must differ.", nil)
			}
			seen[low] = true
		}
		if len(s.app.Hub().OpenAsks(sess.ID)) >= askOpenMax {
			return "", false, obs.E(obs.Conflict, fmt.Sprintf("There are already %d questions open on %s. Wait for an answer (ask op=answer) or withdraw one (ask op=cancel) first.", askOpenMax, sess.Name), nil)
		}
		a := s.app.Hub().Ask(sess.ID, question, options, op, byMap(who, "asks"), nil, nil)
		s.app.Attention().FlagAgent(sess.ID, question)
		s.app.Hub().Note(who, sess.Name, "asked the owner a question")
		where := "No device has this session open: the question waits for the next one, and the session is flagged"
		if v := s.app.Hub().Active(sess.ID); v != nil {
			where = "Asked on " + v.Name
		}
		msg := fmt.Sprintf("%s (question id %s). Read the answer with: ask op=answer id=%s (waits up to 110 s; the answer is given once).", where, a.ID, a.ID)
		return s.withFreshStatus(ctx, msg, own, sess, c), true, nil

	default:
		return "", false, obs.E(obs.BadRequest, fmt.Sprintf("ask has no op %q. Valid ops: choice, confirm, answer, cancel, help.", op), nil)
	}
}
