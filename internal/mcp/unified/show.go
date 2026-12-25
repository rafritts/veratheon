package unified

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/rafritts/veratheon/internal/mux/agenthub"
	"github.com/rafritts/veratheon/internal/obs"
)

const showHelp = `show — put files, diffs, git changes, folders, terminal output, or workspace refs on the owner's device.
Ops:
  file     — open a file (path, line?, end_line?, mode?=view|edit|source, session?, device?)
  diff     — open git diff of a changed file (path, session?, device?)
  changes  — open git changed files list (session?, device?)
  folder   — browse a folder (path?, session?, device?)
  output   — scroll terminal (to=bottom OR find=<text>, session?, device?)
  text     — open plain-text scrollback view (session?, device?)
  ref      — resolve and show a workspace #ref on the owner's device (ref, session?, device?)
  close    — close the side/sheet panel (session?, device?)`

func (s *Server) handleShow(ctx context.Context, c Caller, op string, args map[string]any) (string, bool, error) {
	if op == "help" || op == "" {
		return showHelp, false, nil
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

	sess, err := targetSession(args, list, own, ownErr)
	if err != nil {
		return "", false, err
	}
	if op == "output" && strArg(args, "find") != "" && (own == nil || own.ID != sess.ID) {
		if err := s.requireTerminalWriteGrant(fmt.Sprintf("show op=output find= in %s, another session than this agent's own,", sess.Name), "searched"); err != nil {
			return "", false, err
		}
	}

	cwd := s.app.Files().SessionCwd(ctx, sess.ID)
	home := s.app.HomeDir()
	rel := func(abs string) string {
		if cwd != "" && strings.HasPrefix(abs, cwd+"/") {
			return abs[len(cwd)+1:]
		}
		return tildePath(abs, home)
	}

	v, err := s.pickDevice(sess.ID, strArg(args, "device"), "session", list)
	if err != nil {
		return "", false, err
	}

	var (
		cmd  map[string]any
		what string
		done string
	)

	switch op {
	case "file", "diff", "folder":
		rawPath := strArg(args, "path")
		if op != "folder" && rawPath == "" {
			ex := "show op=" + op + " path=internal/app/server.go"
			if op == "file" {
				ex += " line=42"
			}
			return "", false, obs.E(obs.BadRequest, fmt.Sprintf("show op=%s needs path. Example: %s", op, ex), nil)
		}
		abs, err := s.app.Files().Resolve(cwd, rawPath)
		if err != nil {
			return "", false, obs.E(obs.BadRequest, "That path cannot be used.", err)
		}
		fi, err := os.Stat(abs)
		if err != nil {
			kind := "file"
			if op == "folder" {
				kind = "folder"
			}
			return "", false, obs.E(obs.NotFound, fmt.Sprintf("There is no %s at %s.", kind, tildePath(abs, home)), err)
		}
		if op == "folder" {
			if !fi.IsDir() {
				return "", false, obs.E(obs.BadRequest, fmt.Sprintf("%s is a file. To show it: show op=file path=%s", tildePath(abs, home), rawPath), nil)
			}
			cmd = map[string]any{"kind": "folder", "path": abs}
			r := rel(abs)
			if r == "" {
				r = "."
			}
			what = "opened the folder " + r
		} else if fi.IsDir() {
			return "", false, obs.E(obs.BadRequest, fmt.Sprintf("%s is a folder. To show it: show op=folder path=%s", tildePath(abs, home), rawPath), nil)
		} else if op == "file" {
			line, hasLine, okL := intArg(args, "line")
			endLine, hasEnd, okE := intArg(args, "end_line")
			if hasLine && (!okL || line < 1) {
				return "", false, obs.E(obs.BadRequest, "line is a line number from 1.", nil)
			}
			if hasEnd && (!okE || !hasLine || endLine < line || endLine-line >= 5000) {
				return "", false, obs.E(obs.BadRequest, "end_line needs line, and must be at or after it (show op=file path=a.go line=10 end_line=20).", nil)
			}
			mode := strArg(args, "mode")
			if mode == "" {
				mode = "view"
			}
			if mode != "view" && mode != "edit" && mode != "source" {
				return "", false, obs.E(obs.BadRequest, "mode must be view, edit, or source.", nil)
			}
			cmd = map[string]any{"kind": "file", "path": abs, "mode": mode}
			if hasLine {
				cmd["line"] = line
			}
			if hasEnd {
				cmd["endLine"] = endLine
			}
			at := ""
			if hasLine {
				at = fmt.Sprintf(":%d", line)
				if hasEnd && endLine != line {
					at += fmt.Sprintf("-%d", endLine)
				}
			}
			modeTxt := ""
			if mode != "view" {
				modeTxt = " (" + mode + ")"
			}
			what = fmt.Sprintf("opened %s%s%s", rel(abs), at, modeTxt)
		} else {
			ch, err := s.app.Files().Changes(ctx, filepath.Dir(abs))
			if err != nil {
				return "", false, obs.E(obs.NotFound, fmt.Sprintf("%s is not in a git repository, so it has no diff.", tildePath(abs, home)), err)
			}
			repo, _ := ch["repo"].(string)
			if repo == "" {
				return "", false, obs.E(obs.NotFound, fmt.Sprintf("%s is not in a git repository, so it has no diff.", tildePath(abs, home)), nil)
			}
			found := false
			if rawFiles, ok := ch["files"].([]map[string]any); ok {
				for _, f := range rawFiles {
					if fp, _ := f["path"].(string); fp == abs {
						found = true
						break
					}
				}
			}
			if !found {
				return "", false, obs.E(obs.NotFound, fmt.Sprintf("%s has no changes against the last commit. To show it: show op=file path=%s", rel(abs), rawPath), nil)
			}
			cmd = map[string]any{"kind": "diff", "path": abs}
			what = "opened the diff of " + rel(abs)
		}

	case "changes":
		ch, err := s.app.Files().Changes(ctx, cwd)
		if err != nil {
			return "", false, obs.E(obs.NotFound, fmt.Sprintf("The session's directory %s is not in a git repository.", tildePath(cwd, home)), err)
		}
		repo, _ := ch["repo"].(string)
		if repo == "" {
			return "", false, obs.E(obs.NotFound, fmt.Sprintf("The session's directory %s is not in a git repository.", tildePath(cwd, home)), nil)
		}
		cmd = map[string]any{"kind": "changes"}
		what = "opened the changed files"
		if rawFiles, ok := ch["files"].([]map[string]any); ok {
			var rels []string
			for i, f := range rawFiles {
				if i >= 12 {
					rels = append(rels, "…")
					break
				}
				if r, _ := f["rel"].(string); r != "" {
					rels = append(rels, r)
				}
			}
			done = plural(len(rawFiles), "changed file")
			if len(rels) > 0 {
				done += ": " + strings.Join(rels, ", ")
			}
		}

	case "output":
		to := strArg(args, "to")
		rawFind := strArg(args, "find")
		if to == "bottom" && rawFind == "" {
			cmd = map[string]any{"kind": "output", "to": "bottom"}
			what = "scrolled to the latest output"
		} else if rawFind != "" && to == "" {
			findTxt, ok := agenthub.CleanText(rawFind, 200, false)
			if !ok || findTxt == "" {
				return "", false, obs.E(obs.BadRequest, "find is one line of text, at most 200 characters.", nil)
			}
			cmd = map[string]any{"kind": "output", "find": findTxt}
			what = "scrolled to a match in the output"
		} else {
			return "", false, obs.E(obs.BadRequest, "show op=output needs to=bottom or find=<text>, not both. Example: show op=output find=\"FAIL\"", nil)
		}

	case "text":
		cmd = map[string]any{"kind": "text"}
		what = "opened the plain-text view"

	case "ref":
		return s.handleShowRef(ctx, c, args, sess, own, who, v)

	case "close":
		cmd = map[string]any{"kind": "close"}
		what = "closed the panel"

	default:
		return "", false, obs.E(obs.BadRequest, fmt.Sprintf("show has no op %q. Valid ops: file, diff, changes, folder, output, text, ref, close, help.", op), nil)
	}

	if v == nil {
		if op == "close" || op == "output" {
			return "", false, obs.E(obs.Conflict, "No device has this session open, so there is nothing to change.", nil)
		}
		s.app.Hub().Hold(sess.ID, "show", cmd, byMap(who, what))
		s.app.Hub().Note(who, sess.Name, what+" (held for the next device)")
		suffix := ""
		if done != "" {
			suffix = " " + done + "."
		}
		msg := fmt.Sprintf("No device has this session open. Held for the next device that opens it (for 2 minutes): %s.%s", what, suffix)
		return s.withFreshStatus(ctx, msg, own, sess, c), true, nil
	}

	res, err := s.onDevice(ctx, v, "show", cmd, byMap(who, what))
	if err != nil {
		return "", false, err
	}
	s.app.Hub().Note(who, sess.Name, fmt.Sprintf("%s on %s", what, v.Name))
	if op == "output" && cmd["find"] != nil {
		findStr, _ := cmd["find"].(string)
		if rm, ok := res.(map[string]any); ok {
			if found, _ := rm["found"].(bool); found {
				at := ""
				if ln, ok := rm["line"].(float64); ok && ln > 0 {
					at = fmt.Sprintf(" (%d lines up from the bottom)", int(ln))
				}
				return s.withFreshStatus(ctx, fmt.Sprintf("Found and marked %q on %s%s.", findStr, v.Name, at), own, sess, c), true, nil
			}
		}
		return s.withFreshStatus(ctx, fmt.Sprintf("%q is not in the scrollback on %s.", findStr, v.Name), own, sess, c), true, nil
	}
	capWhat := strings.ToUpper(what[:1]) + what[1:]
	suffix := ""
	if done != "" {
		suffix = " " + done + "."
	}
	return s.withFreshStatus(ctx, fmt.Sprintf("%s on %s.%s", capWhat, v.Name, suffix), own, sess, c), true, nil
}

func (s *Server) handleShowRef(ctx context.Context, c Caller, args map[string]any, sess, own *sessInfo, who string, v *agenthub.View) (string, bool, error) {
	ref := strings.TrimSpace(strArg(args, "ref"))
	if ref == "" {
		return "", false, obs.E(obs.BadRequest, "show op=ref needs ref (e.g. show op=ref ref=\"general/plan.md\" or ref=\"#issues/1\").", nil)
	}
	if !c.HasWorkspace() || s.app.Engine() == nil {
		return "", false, obs.E(obs.NotFound, "No Veratheon workspace is attached to this session. Initialize one with `veratheon workspace init <slug>` and set VERATHEON_WORKSPACE=<slug>.", nil)
	}
	previewTxt, err := s.resolveWorkspaceRef(ctx, c, ref)
	if err != nil {
		return "", false, err
	}
	previewTxt = trunc(previewTxt, 4000)
	if cleaned, ok := agenthub.CleanText(previewTxt, 4000, true); ok && cleaned != "" {
		previewTxt = cleaned
	}
	if v == nil {
		return "", false, obs.E(obs.Conflict, fmt.Sprintf("Resolved %s, but no device has this session open.\n\n%s", ref, previewTxt), nil)
	}
	label := fmt.Sprintf("Workspace %s: %s", c.WorkspaceSlug, ref)
	if _, err := s.onDevice(ctx, v, "link", map[string]any{"copy": previewTxt, "label": trunc(label, 80)}, byMap(who, "shared "+ref)); err != nil {
		return "", false, err
	}
	s.app.Hub().Note(who, sess.Name, fmt.Sprintf("showed workspace ref %s on %s", ref, v.Name))
	return s.withFreshStatus(ctx, fmt.Sprintf("Sent workspace item %s to %s.", ref, v.Name), own, sess, c), true, nil
}
