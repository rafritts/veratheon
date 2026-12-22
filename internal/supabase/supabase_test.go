package supabase

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/obs"
)

const (
	testPublic     = "sb_publishable_test"
	testRestricted = "restricted-jwt"
	wsID           = "6b1f8d0e-0000-4000-8000-000000000001"
)

// request is what the fake Data API saw.
type request struct {
	Method, Path, Query, APIKey, Bearer string
	Body                                map[string]any
}

// fake serves one canned answer and records the request.
func fake(t *testing.T, status int, body string) (*Client, *request) {
	t.Helper()
	seen := &request{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen.Method, seen.Path, seen.Query = r.Method, r.URL.Path, r.URL.RawQuery
		seen.APIKey = r.Header.Get("apikey")
		seen.Bearer = strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		if b, _ := io.ReadAll(r.Body); len(b) > 0 {
			_ = json.Unmarshal(b, &seen.Body)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(srv.Close)
	c, err := New(Config{URL: srv.URL + "/", PublishableKey: testPublic, RestrictedKey: testRestricted})
	if err != nil {
		t.Fatal(err)
	}
	return c, seen
}

func wantCode(t *testing.T, err error, code obs.Code) {
	t.Helper()
	if got := obs.CodeOf(err); got != code {
		t.Fatalf("code = %s, want %s (err: %v)", got, code, err)
	}
}

func TestNewRequiresEverything(t *testing.T) {
	for _, cfg := range []Config{
		{PublishableKey: "p", RestrictedKey: "r"},
		{URL: "u", RestrictedKey: "r"},
		{URL: "u", PublishableKey: "p"},
	} {
		_, err := New(cfg)
		wantCode(t, err, obs.Internal)
	}
}

func TestPlanStatus(t *testing.T) {
	c, seen := fake(t, 200, `[{"plan":"dev","status":"deleting","delete_requested_at":"2026-11-26T10:00:00Z",
		"max_file_bytes":100,"max_blob_bytes":200,"max_bots":3,"max_humans":2,"members":4}]`)
	ps, err := c.PlanStatus(context.Background(), wsID)
	if err != nil {
		t.Fatal(err)
	}
	if seen.Method != http.MethodPost || seen.Path != "/rest/v1/rpc/workspace_plan_status" {
		t.Fatalf("called %s %s", seen.Method, seen.Path)
	}
	if seen.APIKey != testPublic || seen.Bearer != testRestricted {
		t.Fatalf("keys: apikey %q bearer %q", seen.APIKey, seen.Bearer)
	}
	if seen.Body["workspace_id"] != wsID {
		t.Fatalf("body %v", seen.Body)
	}
	want := Caps{MaxFileBytes: 100, MaxBlobBytes: 200, MaxBots: 3, MaxHumans: 2}
	if ps.Plan != "dev" || ps.Status != StatusDeleting || ps.Caps == nil || *ps.Caps != want || ps.Members != 4 {
		t.Fatalf("got %+v", ps)
	}
	if ps.DeleteRequestedAt == nil || !ps.DeleteRequestedAt.Equal(time.Date(2026, 11, 26, 10, 0, 0, 0, time.UTC)) {
		t.Fatalf("delete requested at %v", ps.DeleteRequestedAt)
	}
}

func TestPlanStatusWithoutPlan(t *testing.T) {
	c, _ := fake(t, 200, `[{"plan":null,"status":"active","delete_requested_at":null,
		"max_file_bytes":null,"max_blob_bytes":null,"max_bots":null,"max_humans":null}]`)
	ps, err := c.PlanStatus(context.Background(), wsID)
	if err != nil {
		t.Fatal(err)
	}
	if ps.Plan != "" || ps.Caps != nil || ps.DeleteRequestedAt != nil || ps.Status != StatusActive {
		t.Fatalf("got %+v", ps)
	}
}

func TestPlanStatusNotFound(t *testing.T) {
	c, _ := fake(t, 200, `[]`)
	_, err := c.PlanStatus(context.Background(), wsID)
	wantCode(t, err, obs.WorkspaceNotFound)

	c, _ = fake(t, 400, `{"code":"22P02","message":"invalid input syntax for type uuid"}`)
	_, err = c.PlanStatus(context.Background(), "not-a-uuid")
	wantCode(t, err, obs.WorkspaceNotFound)
}

// Every way of not getting an answer is StoreUnreachable; an answer that
// says the service or its key is wrong is Internal.
func TestFailures(t *testing.T) {
	cases := []struct {
		name   string
		status int
		body   string
		want   obs.Code
	}{
		{"server error", 500, `{}`, obs.AccountsUnreachable},
		{"gateway", 502, `<html>bad gateway</html>`, obs.AccountsUnreachable},
		{"throttled", 429, ``, obs.AccountsUnreachable},
		{"key refused", 401, `{"code":"PGRST301","message":"JWT expired"}`, obs.Internal},
		{"function closed", 403, `{"code":"42501"}`, obs.Internal},
		{"garbled answer", 200, `{not json`, obs.Internal},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c, _ := fake(t, tc.status, tc.body)
			_, err := c.PlanStatus(context.Background(), wsID)
			wantCode(t, err, tc.want)
		})
	}
}

func TestErrorsCarryNoAnswerText(t *testing.T) {
	c, _ := fake(t, 409, `{"code":"23503","message":"Key (workspace_id)=(MARKER-VALUE) is not present","details":"MARKER-VALUE"}`)
	_, err := c.PlanStatus(context.Background(), wsID)
	if err == nil || strings.Contains(err.Error(), "MARKER") {
		t.Fatalf("error carries answer text: %v", err)
	}
	if f := failureOf(err); f == nil || f.Status != 409 || f.SQLState != "23503" {
		t.Fatalf("failure = %+v", f)
	}
}

func TestUnreachable(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	url := srv.URL
	srv.Close()
	c, _ := New(Config{URL: url, PublishableKey: "p", RestrictedKey: "r"})
	_, err := c.PlanStatus(context.Background(), wsID)
	wantCode(t, err, obs.AccountsUnreachable)
}

func TestTimeout(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { <-release }))
	t.Cleanup(func() { close(release); srv.Close() })
	c, _ := New(Config{URL: srv.URL, PublishableKey: "p", RestrictedKey: "r", Timeout: 50 * time.Millisecond})
	start := time.Now()
	_, err := c.PlanStatus(context.Background(), wsID)
	wantCode(t, err, obs.AccountsUnreachable)
	if took := time.Since(start); took > 2*time.Second {
		t.Fatalf("took %v despite a 50ms timeout", took)
	}
}

func TestSeat(t *testing.T) {
	c, seen := fake(t, 200, `[{"seat":2,"members":5}]`)
	got, err := c.Seat(context.Background(), "human-jwt", wsID)
	if err != nil || got != (Seat{Member: true, Number: 2, Members: 5}) {
		t.Fatalf("seat = %+v, %v", got, err)
	}
	if seen.Method != http.MethodPost || seen.Path != "/rest/v1/rpc/workspace_seat" {
		t.Fatalf("called %s %s", seen.Method, seen.Path)
	}
	if seen.Bearer != "human-jwt" {
		t.Fatalf("asked with %q, want the human's own token", seen.Bearer)
	}
	if seen.Body["workspace_id"] != wsID {
		t.Fatalf("body %v", seen.Body)
	}

	c, _ = fake(t, 200, `[]`)
	if got, err := c.Seat(context.Background(), "human-jwt", wsID); err != nil || got.Member {
		t.Fatalf("non-member = %+v, %v", got, err)
	}

	c, _ = fake(t, 401, `{"code":"PGRST303","message":"JWT expired"}`)
	_, err = c.Seat(context.Background(), "expired", wsID)
	wantCode(t, err, obs.BadCredential)

	_, err = c.Seat(context.Background(), "", wsID)
	wantCode(t, err, obs.NoCredential)

	c, _ = fake(t, 400, `{"code":"22P02"}`)
	if got, err := c.Seat(context.Background(), "human-jwt", "nope"); err != nil || got.Member {
		t.Fatalf("malformed id = %+v, %v", got, err)
	}
}

func TestRecordCode(t *testing.T) {
	hash := strings.Repeat("a", 64)
	c, seen := fake(t, 200, `"2026-11-26T10:05:00.123+00:00"`)
	exp, err := c.RecordCode(context.Background(), hash, wsID)
	if err != nil {
		t.Fatal(err)
	}
	if seen.Path != "/rest/v1/rpc/record_one_time_code" || seen.Body["code_hash"] != hash || seen.Body["workspace_id"] != wsID {
		t.Fatalf("called %s with %v", seen.Path, seen.Body)
	}
	if exp.UTC().Minute() != 5 {
		t.Fatalf("expires %v", exp)
	}

	c, _ = fake(t, 409, `{"code":"23505"}`)
	_, err = c.RecordCode(context.Background(), hash, wsID)
	wantCode(t, err, obs.Conflict)
}

func TestPeekCode(t *testing.T) {
	cases := []struct {
		body string
		ws   string
		want obs.Code
	}{
		{`[{"workspace_id":"` + wsID + `","outcome":"valid"}]`, wsID, obs.OK},
		{`[{"workspace_id":null,"outcome":"used"}]`, "", obs.CodeUsed},
		{`[{"workspace_id":null,"outcome":"expired"}]`, "", obs.CodeExpired},
		{`[{"workspace_id":null,"outcome":"unknown"}]`, "", obs.BadCredential},
		{`[{"workspace_id":null,"outcome":"valid"}]`, "", obs.Internal},
		{`[{"workspace_id":null,"outcome":"other"}]`, "", obs.Internal},
		{`[]`, "", obs.Internal},
	}
	for _, tc := range cases {
		c, seen := fake(t, 200, tc.body)
		ws, err := c.PeekCode(context.Background(), strings.Repeat("b", 64))
		wantCode(t, err, tc.want)
		if ws != tc.ws {
			t.Fatalf("%s: workspace %q, want %q", tc.body, ws, tc.ws)
		}
		if seen.Path != "/rest/v1/rpc/peek_one_time_code" {
			t.Fatalf("called %s", seen.Path)
		}
	}
}

func TestConsumeCode(t *testing.T) {
	c, seen := fake(t, 200, `true`)
	if err := c.ConsumeCode(context.Background(), strings.Repeat("b", 64)); err != nil {
		t.Fatal(err)
	}
	if seen.Path != "/rest/v1/rpc/consume_one_time_code" || seen.Body["code_hash"] != strings.Repeat("b", 64) {
		t.Fatalf("called %s with %v", seen.Path, seen.Body)
	}
	c, _ = fake(t, 200, `false`)
	wantCode(t, c.ConsumeCode(context.Background(), strings.Repeat("b", 64)), obs.CodeUsed)
}

func TestMarkFileCreated(t *testing.T) {
	c, seen := fake(t, 200, `true`)
	if err := c.MarkFileCreated(context.Background(), wsID); err != nil {
		t.Fatal(err)
	}
	if seen.Path != "/rest/v1/rpc/mark_file_created" || seen.Body["workspace_id"] != wsID {
		t.Fatalf("called %s with %v", seen.Path, seen.Body)
	}

	c, _ = fake(t, 200, `false`)
	wantCode(t, c.MarkFileCreated(context.Background(), wsID), obs.WorkspaceNotFound)
}

func TestFileCreatedAt(t *testing.T) {
	c, seen := fake(t, 200, `"2026-12-10T09:30:00+00:00"`)
	at, err := c.FileCreatedAt(context.Background(), wsID)
	if err != nil || at == nil || !at.Equal(time.Date(2026, 12, 10, 9, 30, 0, 0, time.UTC)) {
		t.Fatalf("got %v, %v", at, err)
	}
	if seen.Path != "/rest/v1/rpc/workspace_file_created_at" || seen.Body["workspace_id"] != wsID {
		t.Fatalf("called %s with %v", seen.Path, seen.Body)
	}

	c, _ = fake(t, 200, `null`)
	if at, err := c.FileCreatedAt(context.Background(), wsID); err != nil || at != nil {
		t.Fatalf("a workspace whose file was never made: %v, %v", at, err)
	}

	c, _ = fake(t, 404, `{"code":"P0002","message":"no such workspace"}`)
	_, err = c.FileCreatedAt(context.Background(), wsID)
	wantCode(t, err, obs.WorkspaceNotFound)
}
