package unified

import (
	"context"
	"fmt"
	"strings"

	mcpserver "github.com/rafritts/veratheon/internal/mcp/server"
	"github.com/rafritts/veratheon/internal/mcp/verb"
	"github.com/rafritts/veratheon/internal/obs"
)

const enterHelp = `enter — orient yourself on this host, devices, Grants, guide chapters, and attached workspace.
Ops:
  briefing — unified status block (session, device grid, input mode, Grants, reachability, and workspace briefing if attached) [alias: status]
  guide    — read the full agent guide or one chapter (topic=terminals|devices|files|workspace|queues|limits)
  devices  — list every device currently open on this host`

func (s *Server) handleEnter(ctx context.Context, c Caller, op string, args map[string]any) (string, bool, error) {
	if op == "help" {
		return enterHelp, false, nil
	}
	if op == "" || op == "status" {
		op = "briefing"
	}
	if op == "guide" {
		txt, err := Guide(strArg(args, "topic"))
		return txt, false, err
	}
	if err := s.requireAgentControl(); err != nil {
		return "", false, err
	}
	list, err := s.listSessionsWithKeys(ctx)
	if err != nil {
		return "", false, err
	}
	own, _ := s.callerSession(ctx, c, list)
	who := whoLabel(c, own)
	ownName := ""
	if own != nil {
		ownName = own.Name
	}
	s.app.Hub().NoteCaller(who, ownName)

	switch op {
	case "briefing":
		about := own
		if reqSess := strArg(args, "session"); reqSess != "" {
			found, err := findSession(reqSess, list)
			if err != nil {
				return "", false, err
			}
			about = found
		}
		block := s.statusBlock(ctx, about, list, own, c)
		if c.HasWorkspace() && s.app.Engine() != nil {
			if wsBrief := s.workspaceBriefing(ctx, c); wsBrief != "" {
				return block + "\n\n" + wsBrief, false, nil
			}
		}
		return block, false, nil

	case "devices":
		all := s.app.Hub().Devices("")
		if len(all) == 0 {
			return "No device is open on this host.", false, nil
		}
		home := s.app.HomeDir()
		lines := make([]string, 0, len(all))
		for _, v := range all {
			sessName := "?"
			for _, x := range list {
				if x.ID == v.SID {
					sessName = x.Name
					break
				}
			}
			act := s.app.Hub().Active(v.SID)
			inUse := ""
			if act != nil && act.Key == v.Key {
				inUse = " (in use there)"
			}
			ac := "off"
			if v.State.Mode == "inline" {
				ac = "on"
			}
			panel := ""
			if v.State.Panel != nil {
				panel = " · showing " + panelText(v.State.Panel, "", home)
			}
			lines = append(lines, fmt.Sprintf("%s · on %s%s · autocorrect %s%s", deviceLine(v, true), sessName, inUse, ac, panel))
		}
		return strings.Join(lines, "\n"), false, nil

	default:
		return "", false, obs.E(obs.BadRequest, fmt.Sprintf("enter has no op %q. Valid ops: briefing (alias status), guide, devices, help.", op), nil)
	}
}

func (s *Server) workspaceBriefing(ctx context.Context, c Caller) string {
	v, ok := s.wsVerbs["enter"]
	if !ok {
		return ""
	}
	op, ok := v.Find("briefing")
	if !ok {
		return ""
	}
	work, err := op.Build(verb.Args{})
	if err != nil {
		return ""
	}
	ans := s.runWorkspaceOp(ctx, c, v, mcpserver.BuiltCall{Op: op, Work: work}, nil)
	if ans.Refused() {
		return ""
	}
	return ans.Render()
}

func (s *Server) resolveWorkspaceRef(ctx context.Context, c Caller, ref string) (string, error) {
	cleaned := strings.TrimPrefix(strings.TrimSpace(ref), "#")
	switch {
	case strings.HasPrefix(cleaned, "issues/"):
		num := strings.TrimPrefix(cleaned, "issues/")
		txt, err := s.callWorkspaceVerb(ctx, c, "issue", "read", map[string]any{"number": parseNumOrStr(num)})
		return txt, err
	case strings.HasPrefix(cleaned, "queues/"):
		q := strings.TrimPrefix(cleaned, "queues/")
		txt, err := s.callWorkspaceVerb(ctx, c, "queue", "list", map[string]any{"queue": q})
		return txt, err
	default:
		path := strings.TrimPrefix(cleaned, "notes/")
		txt, err := s.callWorkspaceVerb(ctx, c, "note", "read", map[string]any{"path": path})
		return txt, err
	}
}

func parseNumOrStr(s string) any {
	var n int
	if _, err := fmt.Sscanf(s, "%d", &n); err == nil && n > 0 {
		return float64(n)
	}
	return s
}
