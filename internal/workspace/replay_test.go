package workspace

import (
	"context"
	"database/sql"
	"testing"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/storage/memstore"
	"github.com/rafritts/veratheon-tyrant/internal/store"
)

func writeReq(cred Credential, path, body, id string) Request {
	r := req(cred, "note", "write", path)
	r.RequestID = id
	r.Args = map[string]any{"op": "write", "path": path, "body": body, "request_id": id}
	return r
}

func TestAReusedRequestIDForAnotherCallIsRefused(t *testing.T) {
	cases := []struct {
		name      string
		second    func(bot Credential) (Request, Op)
		names     string // the first call, as the refusal names it
		unwritten string
	}{
		{"another path", func(bot Credential) (Request, Op) {
			return writeReq(bot, "general/two", "2", "mv1"), writeNote("general/two", "2", nil)
		}, "note op=write with other arguments", "general/two"},
		{"same path, another body", func(bot Credential) (Request, Op) {
			return writeReq(bot, "general/one", "changed", "mv1"), writeNote("general/one-again", "changed", nil)
		}, "note op=write with other arguments", "general/one-again"},
		{"another op", func(bot Credential) (Request, Op) {
			r := writeReq(bot, "general/three", "3", "mv1")
			r.Op = "append"
			return r, writeNote("general/three", "3", nil)
		}, "note op=write.", "general/three"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			m := newMachine(t, memstore.New(), Config{})
			bot := m.redeem(t, "writer", store.KindBot, store.RankWorking, 0)
			wantCode(t, m.svc.Do(context.Background(), writeReq(bot, "general/one", "1", "mv1"), writeNote("general/one", "1", nil)), obs.OK)

			r, op := c.second(bot)
			got := m.svc.Do(context.Background(), r, op)
			wantCode(t, got, obs.Conflict)
			text := got.Render()
			for _, want := range []string{"request_id mv1 was already used just now", c.names, "nothing from this call was written",
				"fix:     send this call again with a new request_id"} {
				if !contains(text, want) {
					t.Fatalf("missing %q:\n%s", want, text)
				}
			}
			if hasNote(t, m, c.unwritten) {
				t.Fatal("a refused call must write nothing")
			}

			r.RequestID, r.Args["request_id"] = "mv2", "mv2"
			wantCode(t, m.svc.Do(context.Background(), r, op), obs.OK)
			if !hasNote(t, m, c.unwritten) {
				t.Fatal("the call sent again with a new request_id must run")
			}
		})
	}
}

func TestTheSameCallUnderTheSameIDIsReplayed(t *testing.T) {
	m := newMachine(t, memstore.New(), Config{})
	bot := m.redeem(t, "writer", store.KindBot, store.RankWorking, 0)
	runs := 0
	first := m.svc.Do(context.Background(), writeReq(bot, "general/one", "1", "mv1"), writeNote("general/one", "1", &runs))
	// A credential sent as an argument is not part of the call.
	again := writeReq(bot, "general/one", "1", "mv1")
	again.Args["pat"] = "vth_pat_x"
	got := m.svc.Do(context.Background(), again, writeNote("general/one", "1", &runs))
	if got.Render() != first.Render() || runs != 1 {
		t.Fatalf("runs=%d, got:\n%s", runs, got.Render())
	}
	if first.Replayed || !got.Replayed {
		t.Fatalf("Replayed: first %v, again %v", first.Replayed, got.Replayed)
	}
}

// Data is kept with the stored answer, so a door gets the same facts from
// a replay as from the first run.
func TestAReplayCarriesTheFirstRunsData(t *testing.T) {
	m := newMachine(t, memstore.New(), Config{})
	bot := m.redeem(t, "writer", store.KindBot, store.RankWorking, 0)
	op := writeNote("general/one", "1", nil)
	run := op.Run
	op.Run = func(ctx context.Context, tx *Tx) (answer.Answer, error) {
		a, err := run(ctx, tx)
		if err != nil {
			return a, err
		}
		return a.WithData(map[string]string{"made": "general/one"})
	}
	first := m.svc.Do(context.Background(), writeReq(bot, "general/one", "1", "mv1"), op)
	got := m.svc.Do(context.Background(), writeReq(bot, "general/one", "1", "mv1"), op)
	if !got.Replayed || string(got.Data) != string(first.Data) || string(got.Data) != `{"made":"general/one"}` {
		t.Fatalf("replayed=%v data %s, first %s", got.Replayed, got.Data, first.Data)
	}
}

// A row stored before answers kept their call's digest is answered as the
// same call.
func TestAStoredAnswerWithNoDigestIsReplayed(t *testing.T) {
	m := newMachine(t, memstore.New(), Config{})
	bot := m.redeem(t, "writer", store.KindBot, store.RankWorking, 0)
	first := m.svc.Do(context.Background(), writeReq(bot, "general/one", "1", "mv1"), writeNote("general/one", "1", nil))
	err := m.mgr.Write(context.Background(), wsID, func(ctx context.Context, conn *sql.Conn) error {
		_, err := conn.ExecContext(ctx, `UPDATE v_log SET call_digest = NULL`)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	got := m.svc.Do(context.Background(), writeReq(bot, "general/two", "2", "mv1"), writeNote("general/two", "2", nil))
	if got.Render() != first.Render() || hasNote(t, m, "general/two") {
		t.Fatalf("got:\n%s", got.Render())
	}
}
