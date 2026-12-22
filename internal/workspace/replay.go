package workspace

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
)

// storedAnswer is the answer already given to this caller for this request
// id, if there is one from within the replay window. The same call sent
// again is answered with it; another call under the same id is refused,
// since answering it with the first call's answer would drop its change
// unseen. A row kept before calls had a digest is answered as the same
// call. A redeeming agent has no caller to key it to; a dry run changes
// nothing and needs no replay.
func (s *Service) storedAnswer(ctx context.Context, conn *sql.Conn, req Request, c Caller, now time.Time) (answer.Answer, bool, error) {
	if req.RequestID == "" || !c.Known() || req.DryRun {
		return answer.Answer{}, false, nil
	}
	st, ok, err := store.StoredAnswer(ctx, conn, c.ID, req.RequestID, now.Add(-s.cfg.ReplayWindow))
	if err != nil || !ok {
		return answer.Answer{}, false, err
	}
	if st.CallDigest != "" && st.CallDigest != req.digest {
		return answer.Answer{Refusal: reusedID(req, st, now)}, false, nil
	}
	var a answer.Answer
	if err := json.Unmarshal([]byte(st.Answer), &a); err != nil {
		return answer.Answer{}, false, obs.E(obs.Internal, "decode stored answer", err)
	}
	a.Replayed = true
	return a, true, nil
}

// reusedID refuses a call whose request id already answered another call.
func reusedID(req Request, st store.Stored, now time.Time) *answer.Refusal {
	other := st.Verb
	if st.Op != "" {
		other += " op=" + st.Op
	}
	if st.Verb == req.Verb && st.Op == req.Op {
		other += " with other arguments"
	}
	return &answer.Refusal{
		Code: obs.Conflict,
		Why: fmt.Sprintf("request_id %s was already used %s, for another call: %s. That call's answer stands; nothing from this call was written.",
			req.RequestID, answer.Ago(now, st.At), other),
		Resend: "send this call again with a new request_id",
	}
}

// callDigest is what req asks for, as a digest: verb, op, target and
// arguments. request_id is left out, being the key itself, and so is pat,
// a credential rather than part of the call; op is named once.
func callDigest(req Request) string {
	args := make(map[string]any, len(req.Args))
	for k, v := range req.Args {
		switch k {
		case "request_id", "pat", "op":
			continue
		}
		args[k] = v
	}
	call := struct {
		Verb, Op, Target string
		Args             map[string]any
	}{req.Verb, req.Op, req.Target, args}
	b, err := json.Marshal(call) // map keys come out sorted
	if err != nil {
		// An argument JSON cannot carry; fmt prints maps sorted too.
		b = []byte(fmt.Sprintf("%#v", call))
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}
