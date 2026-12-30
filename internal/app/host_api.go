package app

import (
	"net/http"
	"strings"

	"github.com/rafritts/veratheon/internal/mux/hostcfg"
	"github.com/rafritts/veratheon/internal/mux/peers"
)

func (s *Server) handleHostOrPeers(w http.ResponseWriter, r *http.Request, parts []string, access string) {
	if parts[1] == "host" {
		s.handleHost(w, r, parts, access)
		return
	}
	s.handlePeers(w, r, parts, access)
}

func (s *Server) handleHost(w http.ResponseWriter, r *http.Request, parts []string, access string) {
	m := r.Method
	if len(parts) == 2 {
		switch m {
		case http.MethodGet:
			writeJSON(w, http.StatusOK, s.hostInfo())
		case http.MethodPut:
			if access == "peer" {
				writeJSON(w, http.StatusForbidden, map[string]string{"error": "Peers cannot change this host's settings"})
				return
			}
			var body map[string]any
			if err := readJSONBody(r, 64*1024, &body); err != nil {
				writeBodyErr(w, err, "")
				return
			}
			var nextColor string
			rawCol, hasColor := body["color"]
			if hasColor {
				colStr, ok := rawCol.(string)
				if !ok {
					writeJSON(w, http.StatusBadRequest, map[string]string{"error": "color must be a string"})
					return
				}
				cleaned, valid := hostcfg.CleanColor(colStr)
				if !valid {
					writeJSON(w, http.StatusBadRequest, map[string]string{"error": "A colour is one of: " + strings.Join(hostcfg.HostColors, ", ") + ", or none"})
					return
				}
				nextColor = cleaned
			}
			if rawName, ok := body["name"]; ok {
				nameStr, ok := rawName.(string)
				if !ok {
					writeJSON(w, http.StatusBadRequest, map[string]string{"error": "name must be a string"})
					return
				}
				if !s.host.SetName(nameStr) {
					writeJSON(w, http.StatusBadRequest, map[string]string{"error": "A name is at most 64 characters, with no control characters"})
					return
				}
			}
			if hasColor {
				s.host.SetColor(nextColor)
			}
			s.triggerCloudSync()
			writeJSON(w, http.StatusOK, s.hostInfo())
		default:
			writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "Method not allowed"})
		}
		return
	}
	if len(parts) == 4 && parts[2] == "cloud" && parts[3] == "link" {
		if m != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "Method not allowed"})
			return
		}
		var body struct {
			Relink bool `json:"relink"`
		}
		if err := readJSONBody(r, 16*1024, &body); err != nil {
			writeBodyErr(w, err, "")
			return
		}
		if access == "peer" && body.Relink {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "Peers cannot relink an already-linked host"})
			return
		}
		res, err := s.startCloudLink(r.Context(), body.Relink)
		if err != nil {
			writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, res)
		return
	}
	if len(parts) != 3 {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "Not found"})
		return
	}
	switch parts[2] {
	case "agents":
		if m == http.MethodPut {
			if access == "peer" {
				writeJSON(w, http.StatusForbidden, map[string]string{"error": "Peers cannot change agent switches"})
				return
			}
			var body map[string]any
			if err := readJSONBody(r, 64*1024, &body); err != nil {
				writeBodyErr(w, err, "Expected { enabled } or { terminals }")
				return
			}
			if v, ok := body["enabled"]; ok {
				on, ok := v.(bool)
				if !ok {
					writeJSON(w, http.StatusBadRequest, map[string]string{"error": "enabled must be a boolean"})
					return
				}
				s.hub.SetEnabled(on)
				if !on {
					s.attention.ClearAllAgent()
					s.RefreshLists()
				}
			}
			if v, ok := body["terminals"]; ok {
				on, ok := v.(bool)
				if !ok {
					writeJSON(w, http.StatusBadRequest, map[string]string{"error": "terminals must be a boolean"})
					return
				}
				s.hub.SetTerminals(on)
			}
		} else if m != http.MethodGet {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "Method not allowed"})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"enabled":   s.hub.Enabled(),
			"terminals": s.hub.Terminals(),
			"log":       s.hub.Log(),
		})
	case "overview":
		if m != http.MethodGet {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "Method not allowed"})
			return
		}
		writeJSON(w, http.StatusOK, s.buildOverview(r.Context()))
	case "reach":
		if m != http.MethodGet {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "Method not allowed"})
			return
		}
		writeJSON(w, http.StatusOK, peers.Public(s.reach.Get(false)))
	case "update":
		s.handleHostUpdate(w, r, access)
	default:
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "Not found"})
	}
}

func (s *Server) handlePeers(w http.ResponseWriter, r *http.Request, parts []string, access string) {
	m := r.Method
	peerList := func() map[string]any {
		snap := s.peers.Snapshot()
		snap["self"] = s.hostInfo()
		return snap
	}
	if len(parts) == 2 {
		if m != http.MethodGet {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "Method not allowed"})
			return
		}
		writeJSON(w, http.StatusOK, peerList())
		return
	}
	if len(parts) != 3 {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "Not found"})
		return
	}
	if m != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "Method not allowed"})
		return
	}
	if parts[2] == "refresh" {
		s.peers.Refresh(true)
		writeJSON(w, http.StatusOK, peerList())
		return
	}
	if access == "peer" {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "Peers cannot modify this host's peer list"})
		return
	}
	var body struct {
		Origin string `json:"origin"`
		ID     string `json:"id"`
	}
	if err := readJSONBody(r, 64*1024, &body); err != nil {
		writeBodyErr(w, err, "")
		return
	}
	switch parts[2] {
	case "add":
		if s.peers.AddManual(body.Origin) == "" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Give an address like name.example or https://name.example:8372"})
			return
		}
	case "remove":
		if !s.peers.RemoveManual(body.Origin) {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "That address is not on the list"})
			return
		}
	case "hide":
		if !s.peers.SetHidden(body.ID, true) {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Bad host id"})
			return
		}
	case "unhide":
		if !s.peers.SetHidden(body.ID, false) {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Bad host id"})
			return
		}
	default:
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "Not found"})
		return
	}
	s.triggerCloudSync()
	writeJSON(w, http.StatusOK, peerList())
}
