package unified

import (
	"context"
	"fmt"
	"strings"

	"github.com/rafritts/veratheon/internal/obs"
)

const enterHelp = `enter — orient yourself on this host, devices, Grants, and guide chapters.
Ops:
  briefing — multiplexer status block (session, device grid, input mode, Grants, reachability) [alias: status]
  guide    — read the full agent guide or one chapter (topic=terminals|devices|files|limits)
  devices  — list every device currently open on this host`

func (s *Server) handleEnter(ctx context.Context, c Caller, op string, args map[string]any) (string, bool, error) {
	if op == "help" {
		return enterHelp, false, nil
	}
	if op == "" || op == "status" {
		op = "briefing"
	}
	if op == "guide" {
		topic := strings.ToLower(strings.TrimSpace(strArg(args, "topic")))
		txt, err := Guide(topic)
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
		return s.statusBlock(ctx, about, list, own, c), false, nil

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
