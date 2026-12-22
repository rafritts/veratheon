// Package supabase is the workspace service's client for what it asks
// Supabase (VERATHEON_SUPABASE.md section 5): a workspace's plan, caps and
// status, whether a human is a member, one-time codes, and marking a
// workspace's file created. It speaks plain HTTP to the Data API.
//
// The service holds a restricted key that can run its functions and select
// from no table. It never holds Supabase's secret key. Membership is asked
// with the human's own token instead, so the answer is subject to Supabase's
// row-level security.
//
// Every failure to get an answer (network, timeout, 5xx, throttling) is
// obs.AccountsUnreachable: retryable, and logged as a failure of something the
// service depends on. The caller decides whether a cached answer will do.
package supabase

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/obs"
)

// Config is how to reach one Supabase project.
type Config struct {
	// URL is the project address, e.g. http://127.0.0.1:54321.
	URL string
	// PublishableKey is the project's public key. The API gateway wants it
	// on every request; it grants nothing by itself.
	PublishableKey string
	// RestrictedKey is the workspace service's own key: a JWT for the
	// workspace_service database user, which may only run its functions.
	RestrictedKey string
	// OpsIngestKey is the separate key for the ops schema's functions:
	// operational events and feedback reports. Empty: reports cannot be
	// sent from this machine, and RecordFeedback says so.
	OpsIngestKey string
	// Timeout bounds each request. Zero means 3 seconds.
	Timeout time.Duration
	// HTTP replaces the default transport. Tests use it.
	HTTP *http.Client
}

// Client is safe for concurrent use.
type Client struct {
	base       string
	publicKey  string
	restricted string
	opsIngest  string
	timeout    time.Duration
	http       *http.Client
}

// New checks the configuration and returns a client.
func New(cfg Config) (*Client, error) {
	if cfg.URL == "" || cfg.PublishableKey == "" || cfg.RestrictedKey == "" {
		return nil, obs.E(obs.Internal, "supabase: URL, publishable key and restricted key are all required", nil)
	}
	c := &Client{
		base:       strings.TrimRight(cfg.URL, "/"),
		publicKey:  cfg.PublishableKey,
		restricted: cfg.RestrictedKey,
		opsIngest:  cfg.OpsIngestKey,
		timeout:    cfg.Timeout,
		http:       cfg.HTTP,
	}
	if c.timeout <= 0 {
		c.timeout = 3 * time.Second
	}
	if c.http == nil {
		c.http = &http.Client{}
	}
	return c, nil
}

// apiError is a PostgREST error body. Only the SQLSTATE is kept: message
// and details can quote the values involved, which may be content.
type apiError struct {
	Code string `json:"code"`
}

// Failure is a request that reached Supabase and was answered with an error.
// It is the cause inside the *obs.Error a method returns, so a caller can
// tell, say, a taken hash (SQLSTATE 23505) from other refusals.
type Failure struct {
	Status   int    // HTTP status
	SQLState string // PostgREST's code, "" if the body had none
}

func (f *Failure) Error() string {
	return "http " + strconv.Itoa(f.Status) + " sqlstate " + f.SQLState
}

// RPC calls a database function with the restricted key and decodes its
// JSON result into out (nil to discard). storage/supalock uses it too.
func (c *Client) RPC(ctx context.Context, fn string, args, out any) error {
	return c.rpcWith(ctx, c.restricted, fn, args, out)
}

// rpcWith calls a database function with the given key.
func (c *Client) rpcWith(ctx context.Context, key, fn string, args, out any) error {
	body, err := json.Marshal(args)
	if err != nil {
		return obs.Ef(obs.Internal, err, "supabase: encode arguments of %s", fn)
	}
	return c.do(ctx, http.MethodPost, "/rest/v1/rpc/"+fn, key, body, out, "rpc "+fn)
}

func (c *Client) do(ctx context.Context, method, path, bearer string, body []byte, out any, what string) error {
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()

	var rd io.Reader
	if body != nil {
		rd = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, rd)
	if err != nil {
		return obs.Ef(obs.Internal, err, "supabase: build request for %s", what)
	}
	req.Header.Set("apikey", c.publicKey)
	req.Header.Set("Authorization", "Bearer "+bearer)
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	resp, err := c.http.Do(req)
	if err != nil {
		return obs.Ef(obs.AccountsUnreachable, err, "supabase: %s: no answer", what)
	}
	defer func() { _ = resp.Body.Close() }()
	// Answers here are a few hundred bytes; the cap guards against a proxy's
	// error page.
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return obs.Ef(obs.AccountsUnreachable, err, "supabase: %s: read answer", what)
	}

	if resp.StatusCode >= 300 {
		var ae apiError
		_ = json.Unmarshal(raw, &ae)
		f := &Failure{Status: resp.StatusCode, SQLState: ae.Code}
		return obs.Ef(codeForStatus(resp.StatusCode), f, "supabase: %s: refused", what)
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return obs.Ef(obs.Internal, err, "supabase: %s: decode answer", what)
	}
	return nil
}

// codeForStatus classifies an error answer. Throttling and server errors are
// worth retrying; anything else from the restricted key means the service or
// its key is wrong, which is a defect. Methods refine this where a status
// means something to their caller (an expired human token, a taken hash).
func codeForStatus(status int) obs.Code {
	switch {
	case status == http.StatusTooManyRequests, status >= 500:
		return obs.AccountsUnreachable
	}
	return obs.Internal
}

// failureOf returns the Failure inside err, or nil.
func failureOf(err error) *Failure {
	var f *Failure
	if errors.As(err, &f) {
		return f
	}
	return nil
}
