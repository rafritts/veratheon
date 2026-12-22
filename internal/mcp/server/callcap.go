package server

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/identity"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/ratelimit"
)

// The door counts calls, in memory on each machine, before any workspace
// file is opened: a refused call costs a map lookup and writes nothing,
// to the workspace or its log. A bot working through a model never comes
// near the caps; a script does.

// capCalls counts the call against its PAT and its workspace, and answers
// the refusal when either is over its cap (a nil Refusal when neither
// is). The workspace is counted only when the bot is within its own, so a
// bot held back by its own cap does not use up its workspace's.
func (s *Server) capCalls(ctx context.Context, pat identity.PAT) (answer.Answer, error) {
	if c := obs.CallFrom(ctx); c != nil {
		c.Workspace = pat.WorkspaceID
	}
	botCap, wsCap, demo := s.botCalls.Max(), s.wsCalls.Max(), ""
	if s.cfg.Demo != nil && s.cfg.Demo(pat.WorkspaceID) {
		botCap, wsCap, demo = botCap/2, wsCap/2, " (half the usual cap, as this is a demo workspace)"
	}
	if ok, wait := s.botCalls.TakeUpTo(pat.Hash, botCap); !ok {
		return limited(ctx, "bot", botCap, wait, credentialTag(pat),
			fmt.Sprintf("Over the cap of %d calls a minute from one bot%s, so nothing was done; wait %s.", botCap, demo, seconds(wait)), nil)
	}
	if ok, wait := s.wsCalls.TakeUpTo(pat.WorkspaceID, wsCap); !ok {
		return limited(ctx, "workspace", wsCap, wait, credentialTag(pat),
			fmt.Sprintf("Over the cap of %d calls a minute from all of this workspace's bots together%s, so nothing was done; wait %s.", wsCap, demo, seconds(wait)), nil)
	}
	return answer.Answer{}, nil
}

// failedCredential counts a call whose PAT was missing or invalid against
// the caller's address, and answers the refusal once the address is over
// its cap: past it, such calls are answered without being checked further.
// A call with a valid PAT from the same address is not held back.
func (s *Server) failedCredential(ctx context.Context, header http.Header) (answer.Answer, error) {
	ok, wait := s.failed.Take(header.Get(addrHeader))
	if ok {
		return answer.Answer{}, nil
	}
	fix := requestCall
	return limited(ctx, "address", s.failed.Max(), wait, "",
		fmt.Sprintf("Over the cap of %d calls a minute without a valid PAT from one address, so nothing was done; wait %s, then send a valid PAT or request one with a one-time code.", s.failed.Max(), seconds(wait)), &fix)
}

// maxBadPATs bounds the short-lived cache of PAT hashes recently refused by
// a workspace (evicted or unknown), so replayed evicted PATs stop at the
// address's failed-credential cap without opening the workspace or spending
// its call cap.
const maxBadPATs = 10000

// noteFailedCredential counts a PAT the workspace refused (evicted, or
// never issued there) against the address and remembers its hash briefly so
// a script replaying one meets the address's cap too.
func (s *Server) noteFailedCredential(patHash string, header http.Header, a answer.Answer) {
	if a.Refusal == nil {
		return
	}
	switch a.Refusal.Code {
	case obs.BadCredential, obs.Evicted:
		s.failed.Allow(header.Get(addrHeader))
		if patHash != "" {
			s.badPATMu.Lock()
			if len(s.badPATs) >= maxBadPATs {
				clear(s.badPATs)
			}
			s.badPATs[patHash] = badPAT{code: a.Refusal.Code, until: s.now().Add(time.Minute)}
			s.badPATMu.Unlock()
		}
	}
}

func (s *Server) checkBadPAT(patHash string) (obs.Code, bool) {
	if patHash == "" {
		return "", false
	}
	now := s.now()
	s.badPATMu.Lock()
	b, ok := s.badPATs[patHash]
	if ok && !now.Before(b.until) {
		delete(s.badPATs, patHash)
		ok = false
	}
	s.badPATMu.Unlock()
	return b.code, ok
}

// limited is the refusal for a call over a cap. The call line names which
// cap, its number and the bot's PAT by the start of its hash, so an owner
// or support can see who is held back; nothing goes to the workspace.
func limited(ctx context.Context, which string, capped int, wait time.Duration, credential, why string, fix *answer.Call) (answer.Answer, error) {
	obs.CallFrom(ctx).SetLimited(which, capped, ratelimit.Seconds(wait), "credential", credential)
	return refuse(obs.E(obs.RateLimited, "call over the "+which+" cap", nil), why, fix)
}

// credentialTag names a PAT in a log line by the start of the hash the
// workspace file stores for it, which finds the bot there and cannot be
// turned back into the PAT.
func credentialTag(p identity.PAT) string {
	if len(p.Hash) < 12 {
		return p.Hash
	}
	return p.Hash[:12]
}

func seconds(wait time.Duration) string {
	if n := ratelimit.Seconds(wait); n != 1 {
		return fmt.Sprintf("%d seconds", n)
	}
	return "1 second"
}
