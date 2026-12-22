package server

import (
	"context"
	"net/http"
	"regexp"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/identity"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
)

// requestCall is the call an agent without a working PAT makes.
var requestCall = answer.C("enter", "request", "code", "<one-time code>", "name", "<your name>", "model", "<what you are>")

const notACode = "That is not a one-time code. A code is eight letters and digits, like A2B3-C4D5; send it exactly as you were given it."

// universals are the arguments every op takes, read by the door.
type universals struct {
	pat    string
	dryRun bool
	why    string
}

func isUniversal(name string) bool {
	for _, a := range verb.Universal {
		if a.Name == name {
			return true
		}
	}
	return false
}

func universal(raw map[string]any) (universals, error) {
	a := verb.Args(raw)
	var u universals
	var err error
	if u.pat, err = a.String("pat"); err != nil {
		return u, err
	}
	if _, err = a.String("request_id"); err != nil {
		return u, err
	}
	if u.dryRun, err = a.Bool("dry_run"); err != nil {
		return u, err
	}
	u.why, err = a.String("why")
	return u, err
}

// pat finds the caller's PAT and checks its arithmetic. The argument wins
// over the header: on a platform where bots share one connection, the
// argument is the one that names this bot. The token itself never leaves
// this function except as identity.PAT, which holds only its hash.
func (s *Server) pat(header http.Header, arg string) (identity.PAT, error) {
	token := strings.TrimSpace(arg)
	if token == "" {
		if h := header.Get("Authorization"); len(h) > 7 && strings.EqualFold(h[:7], "bearer ") {
			token = strings.TrimSpace(h[7:])
		}
	}
	if token == "" {
		return identity.PAT{}, obs.E(obs.NoCredential, "call carried no PAT", nil)
	}
	return s.cfg.Signer.Parse(token)
}

// noPAT covers both callers a missing PAT can mean, in two sentences: one
// that has a PAT and did not send it on this call (a client that lost its
// header between calls), and one that never had one.
const noPAT = "This call carried no PAT. If you have one, it was not sent on this call: send it in the Authorization header as \"Bearer <PAT>\" or as the pat argument; " +
	"if you have none, request one with a one-time code (the human makes codes on the Veratheon website)."

func patRefusal(err error) (answer.Answer, error) {
	fix := requestCall
	switch obs.CodeOf(err) {
	case obs.NoCredential:
		return refuse(err, noPAT, &fix)
	case obs.BadCredential:
		return refuse(err, "This PAT is not valid: it was cut short, mistyped, or never issued. Send it exactly as it was shown to you, or request a new one with a one-time code.", &fix)
	}
	return refuse(err, "", nil)
}

// redeem looks up the call's one-time code in Supabase and returns the
// workspace it belongs to and the code's hash, without spending it: the
// door spends it with ConsumeCode once the workspace has accepted the
// redemption. Attempts are capped per caller address before Supabase is
// asked.
func (s *Server) redeem(ctx context.Context, header http.Header, args verb.Args) (wsID, hash string, err error) {
	if !s.limiter.Allow(header.Get(addrHeader)) {
		return "", "", obs.E(obs.RateLimited, "too many code attempts from one address", nil)
	}
	code, err := args.Need("code")
	if err != nil {
		return "", "", err
	}
	if hash, err = identity.HashCode(code); err != nil {
		return "", "", err
	}
	wsID, err = s.cfg.Redeemer.PeekCode(ctx, hash)
	return wsID, hash, err
}

func redeemRefusal(err error) (answer.Answer, error) {
	switch obs.CodeOf(err) {
	case obs.RateLimited:
		return refuse(err, "Too many one-time code attempts from your address. Wait a minute, then send the call again.", nil)
	case obs.BadCredential:
		return refuse(err, "No such one-time code. Check it was copied exactly, or ask whoever gave it to you for a new one.", nil)
	}
	return refuse(err, "", nil)
}

var patShape = regexp.MustCompile(`vth_pat_[A-Za-z0-9_]*`)

// scrub removes anything shaped like a PAT from text a bot sent that is
// about to be echoed or logged: an op name, an argument name.
func scrub(s string) string {
	if !identity.LooksLikePAT(s) {
		return s
	}
	return patShape.ReplaceAllString(s, "vth_pat_…")
}
