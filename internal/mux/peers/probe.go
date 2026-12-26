package peers

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/rafritts/veratheon/internal/mux/hostcfg"
	"github.com/rafritts/veratheon/internal/obs"
)

const (
	peersFile = "peers.json"
	bodyCap   = 64 * 1024
)

// Timings configures refresh, probe timeout, trust, drop, grace, and retry windows.
type Timings struct {
	Refresh   time.Duration
	Timeout   time.Duration
	Trust     time.Duration
	Drop      time.Duration
	Grace     time.Duration
	DemandGap time.Duration
	Retry     time.Duration
	RetryFor  time.Duration
}

func envDurationMS(key string, def int) time.Duration {
	if n, err := strconv.Atoi(os.Getenv("VERATHEON_" + key)); err == nil && n >= 0 {
		return time.Duration(n) * time.Millisecond
	}
	return time.Duration(def) * time.Millisecond
}

// DefaultTimings reads optional env overrides with production defaults.
func DefaultTimings() Timings {
	refresh := envDurationMS("PEER_REFRESH_MS", 60_000)
	drop := envDurationMS("PEER_DROP_MS", 3*24*3600_000)
	return Timings{
		Refresh:   refresh,
		Timeout:   envDurationMS("PEER_TIMEOUT_MS", 3000),
		Trust:     envDurationMS("PEER_TRUST_MS", int(drop/time.Millisecond)),
		Drop:      drop,
		Grace:     envDurationMS("PEER_GRACE_MS", int(refresh/time.Millisecond)*2+30_000),
		DemandGap: envDurationMS("PEER_DEMAND_GAP_MS", 5000),
		Retry:     envDurationMS("PEER_RETRY_MS", 2000),
		RetryFor:  envDurationMS("PEER_RETRY_FOR_MS", 60_000),
	}
}

// BuildReply is the validated peer identity parsed from /api/build.
type BuildReply struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Color       string `json:"color"`
	Interface   int    `json:"interface"`
	Build       string `json:"build"`
	CommittedAt int64  `json:"committedAt"`
	CloudLinked *bool  `json:"cloudLinked,omitempty"`
}

// ParseBuildReply validates a peer's /api/build JSON payload.
func ParseBuildReply(data []byte) (BuildReply, error) {
	var raw struct {
		ID          string `json:"id"`
		CommittedAt int64  `json:"committedAt"`
		Host        *struct {
			ID          string `json:"id"`
			Name        string `json:"name"`
			Color       string `json:"color"`
			Interface   int    `json:"interface"`
			CloudLinked *bool  `json:"cloudLinked"`
		} `json:"host"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return BuildReply{}, err
	}
	if raw.Host == nil {
		return BuildReply{}, obs.E(obs.BadRequest, "not veratheon", nil)
	}
	if !hostcfg.ValidHostID(raw.Host.ID) {
		return BuildReply{}, obs.E(obs.BadRequest, "bad host id", nil)
	}
	if raw.Host.Interface < 1 {
		return BuildReply{}, obs.E(obs.BadRequest, "bad interface", nil)
	}
	name := strings.TrimSpace(raw.Host.Name)
	if name == "" {
		name = raw.Host.ID
	}
	if len(name) > 64 {
		name = name[:64]
	}
	build := raw.ID
	if len(build) > 64 {
		build = build[:64]
	}
	col, _ := hostcfg.CleanColor(raw.Host.Color)
	ca := raw.CommittedAt
	if ca < 0 {
		ca = 0
	}
	return BuildReply{
		ID:          raw.Host.ID,
		Name:        name,
		Color:       col,
		Interface:   raw.Host.Interface,
		Build:       build,
		CommittedAt: ca,
		CloudLinked: raw.Host.CloudLinked,
	}, nil
}

type probeError struct {
	err      error
	definite bool
}

func (e *probeError) Error() string { return e.err.Error() }

// Probe fetches origin/api/build and returns the verified BuildReply.
// Errors with definite=true mean the origin answered and is definitely not Veratheon.
func Probe(ctx context.Context, origin string, timeout time.Duration, client *http.Client) (BuildReply, error) {
	if client == nil {
		client = &http.Client{
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		}
	}
	pctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(pctx, http.MethodGet, origin+"/api/build", nil)
	if err != nil {
		return BuildReply{}, &probeError{err: err, definite: true}
	}
	req.Header.Set("Accept", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return BuildReply{}, &probeError{err: err, definite: false}
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		noAns := resp.StatusCode == 502 || resp.StatusCode == 503 || resp.StatusCode == 504
		return BuildReply{}, &probeError{err: fmt.Errorf("HTTP %d", resp.StatusCode), definite: !noAns}
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, bodyCap+1))
	if err != nil {
		return BuildReply{}, &probeError{err: err, definite: false}
	}
	if len(data) > bodyCap {
		return BuildReply{}, &probeError{err: obs.E(obs.TooLarge, "reply too large", nil), definite: true}
	}
	br, err := ParseBuildReply(data)
	if err != nil {
		return BuildReply{}, &probeError{err: err, definite: true}
	}
	return br, nil
}
