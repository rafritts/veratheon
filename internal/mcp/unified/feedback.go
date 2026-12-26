package unified

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/rafritts/veratheon/internal/app"
	"github.com/rafritts/veratheon/internal/mux/agenthub"
	"github.com/rafritts/veratheon/internal/mux/hostcfg"
	"github.com/rafritts/veratheon/internal/obs"
)

const feedbackHelp = `feedback — report a Veratheon bug or friction directly to the Veratheon team (fire-and-forget).

PRIVACY RULE (STRICT):
  NEVER include project data of any kind — no source code, datasets, file contents,
  repo/customer names, file paths from private projects, API keys, tokens, or secrets.
  Include ONLY generic steps to reproduce or how you encountered the Veratheon bug.

Ops:
  list   — show all currently submitted bugs and when they were submitted (call this first to avoid duplicates)
  create — submit a new bug/friction report (title, steps, kind?=bug|friction|suggestion, area?=mcp|terminal|ui|mobile|tailscale|cli|cloud|other, expected?, actual?, duplicate_ok?=false)
           Also returns the full list of currently submitted bugs and when they were submitted.`

const feedbackFile = "feedback.json"

var (
	validFeedbackKinds = map[string]bool{"bug": true, "friction": true, "suggestion": true}
	validFeedbackAreas = map[string]bool{
		"": true, "mcp": true, "terminal": true, "ui": true, "mobile": true,
		"tailscale": true, "cli": true, "cloud": true, "other": true,
	}
	secretPatterns = []*regexp.Regexp{
		regexp.MustCompile(`-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----`),
		regexp.MustCompile(`\b(?:ghp|gho|ghu|ghs|ghr|glpat)_[A-Za-z0-9_-]{20,}\b`),
		regexp.MustCompile(`\b(?:github_pat|sbp|sb_secret)_[A-Za-z0-9_]{16,}\b`),
		regexp.MustCompile(`\b(?:sk-(?:proj-|ant-|live-|test-)?|vth_(?:host|brw)_)[A-Za-z0-9_-]{16,}\b`),
		regexp.MustCompile(`\b(?:AKIA|ASIA)[0-9A-Z]{16}\b|\bAIza[0-9A-Za-z_-]{35}\b`),
		regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}\b`),
		regexp.MustCompile(`\bxox[baprs]-[A-Za-z0-9-]{10,}\b|://[^\s:@/]+:[^\s@/]+@`),
		regexp.MustCompile(`(?i)\b(?:authorization:\s*)?bearer\s+\S{12,}|/(?:Users|home)/[A-Za-z0-9._-]+/`),
	}
	wordRe     = regexp.MustCompile(`[a-z0-9]+`)
	stopWords  = map[string]bool{"the": true, "and": true, "for": true, "with": true, "when": true, "that": true, "this": true, "from": true, "into": true, "does": true, "not": true, "cant": true, "cannot": true, "veratheon": true}
	feedbackMu sync.Mutex
)

// FeedbackReport is one submitted Veratheon bug/friction report.
type FeedbackReport struct {
	ID        string `json:"id"`
	Kind      string `json:"kind"`
	Area      string `json:"area,omitempty"`
	Title     string `json:"title"`
	Steps     string `json:"steps,omitempty"`
	Expected  string `json:"expected,omitempty"`
	Actual    string `json:"actual,omitempty"`
	Build     string `json:"build,omitempty"`
	OS        string `json:"os,omitempty"`
	Agent     string `json:"agent,omitempty"`
	Status    string `json:"status,omitempty"`
	CreatedAt string `json:"created_at"`
}

type feedbackDisk struct {
	Reports []FeedbackReport `json:"reports"`
}

func sameOriginURL(a, b string) bool {
	ua, err1 := url.Parse(a)
	ub, err2 := url.Parse(b)
	if err1 != nil || err2 != nil || ua.Host == "" || ub.Host == "" {
		return false
	}
	return strings.EqualFold(ua.Scheme, ub.Scheme) && strings.EqualFold(ua.Host, ub.Host)
}

func (s *Server) feedbackEndpoint() (endpoint string, hostToken string, enabled bool) {
	if s.feedbackURL == "off" {
		return "", "", false
	}
	cloudCfg, cloudOK := app.LoadCloudConfig(s.app.ConfigDir())
	if s.feedbackURL != "" {
		ep := strings.TrimRight(s.feedbackURL, "/")
		if cloudOK && sameOriginURL(ep, cloudCfg.URL) {
			hostToken = cloudCfg.Token
		}
		return ep, hostToken, true
	}
	if envURL := strings.TrimSpace(os.Getenv("VERATHEON_FEEDBACK_URL")); envURL != "" {
		if strings.EqualFold(envURL, "off") {
			return "", "", false
		}
		ep := strings.TrimRight(envURL, "/")
		if cloudOK && sameOriginURL(ep, cloudCfg.URL) {
			hostToken = cloudCfg.Token
		}
		return ep, hostToken, true
	}
	if cloudOK {
		return strings.TrimRight(cloudCfg.URL, "/") + "/api/feedback", cloudCfg.Token, true
	}
	base := strings.TrimRight(strings.TrimSpace(os.Getenv("VERATHEON_CLOUD_URL")), "/")
	if base == "" {
		base = app.DefaultCloudURL
	}
	return base + "/api/feedback", "", true
}

func (s *Server) feedbackHTTPClient(timeout time.Duration) *http.Client {
	if s.feedbackClient != nil {
		return s.feedbackClient
	}
	return &http.Client{
		Timeout: timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

func (s *Server) handleFeedback(ctx context.Context, c Caller, op string, args map[string]any) (string, bool, error) {
	if op == "help" || op == "" {
		return feedbackHelp, false, nil
	}
	if err := s.requireAgentControl(); err != nil {
		return "", false, err
	}
	list, _ := s.listSessionsWithKeys(ctx)
	own, _ := s.callerSession(ctx, c, list)
	who := whoLabel(c, own)
	ownName := ""
	if own != nil {
		ownName = own.Name
	}
	s.app.Hub().NoteCaller(who, ownName)

	switch op {
	case "list":
		reports := s.mergedFeedback(ctx)
		return formatFeedbackList(reports, "Currently submitted Veratheon feedback:") +
			"\n\nBefore submitting, confirm your issue isn't already listed above. " +
			"To submit a new report: feedback op=create title=\"...\" steps=\"...\" " +
			"(NEVER include project data, source code, datasets, or secrets).", false, nil

	case "create":
		rawTitle := strArg(args, "title")
		rawSteps := strArg(args, "steps")
		if rawTitle == "" || rawSteps == "" {
			return "", false, obs.E(obs.BadRequest,
				`feedback op=create needs title and steps. NEVER include project data, source code, datasets, or secrets — only generic reproduction steps. Example: feedback op=create kind=bug area=mcp title="terminal op=read returns empty on fresh session" steps="1. Create a new tmux session. 2. Immediately call terminal op=read."`,
				nil,
			)
		}
		title, ok := agenthub.CleanText(rawTitle, 160, false)
		if !ok || title == "" {
			return "", false, obs.E(obs.BadRequest, "title must be one line of at most 160 characters.", nil)
		}
		steps, ok := agenthub.CleanText(rawSteps, 2000, true)
		if !ok || steps == "" {
			return "", false, obs.E(obs.BadRequest, "steps must be at most 2000 characters with no control characters.", nil)
		}
		kind := strings.ToLower(strings.TrimSpace(strArg(args, "kind")))
		if kind == "" {
			kind = "bug"
		}
		if !validFeedbackKinds[kind] {
			return "", false, obs.E(obs.BadRequest, "kind must be one of: bug, friction, suggestion.", nil)
		}
		area := strings.ToLower(strings.TrimSpace(strArg(args, "area")))
		if !validFeedbackAreas[area] {
			return "", false, obs.E(obs.BadRequest, "area must be one of: mcp, terminal, ui, mobile, tailscale, cli, cloud, other.", nil)
		}
		expected := ""
		if raw := strArg(args, "expected"); raw != "" {
			cleaned, ok := agenthub.CleanText(raw, 500, true)
			if !ok {
				return "", false, obs.E(obs.BadRequest, "expected must be at most 500 characters.", nil)
			}
			expected = cleaned
		}
		actual := ""
		if raw := strArg(args, "actual"); raw != "" {
			cleaned, ok := agenthub.CleanText(raw, 500, true)
			if !ok {
				return "", false, obs.E(obs.BadRequest, "actual must be at most 500 characters.", nil)
			}
			actual = cleaned
		}

		if looksLikeSecret(title, steps, expected, actual) {
			return "", false, obs.E(obs.BadRequest,
				"Refused: report appears to contain an API key, token, or private key. NEVER send project data, source code, datasets, or secrets — redact everything and send only generic reproduction steps.",
				nil,
			)
		}

		existing := s.mergedFeedback(ctx)
		dupOK, _ := args["duplicate_ok"].(bool)
		if !dupOK {
			if match := findDuplicateFeedback(title, existing); match != nil {
				return "", false, obs.E(obs.LikelyDuplicate,
					fmt.Sprintf(
						"A similar report was already submitted (%s, %s): %q. Nothing was sent. Review the existing reports below, or call again with duplicate_ok=true if this is a distinct bug.\n\n%s",
						match.ID,
						formatWhen(match.CreatedAt),
						match.Title,
						formatFeedbackList(existing, "Currently submitted Veratheon feedback:"),
					),
					nil,
				)
			}
		}

		now := time.Now().UTC().Format(time.RFC3339)
		report := FeedbackReport{
			ID:        newFeedbackID(),
			Kind:      kind,
			Area:      area,
			Title:     title,
			Steps:     steps,
			Expected:  expected,
			Actual:    actual,
			Build:     s.app.BuildInfo().ID,
			OS:        fmt.Sprintf("%s (%s)", runtime.GOOS, runtime.GOARCH),
			Agent:     who,
			Status:    "open",
			CreatedAt: now,
		}
		s.saveLocalFeedback(report)
		s.app.Hub().Note(who, ownName, "submitted Veratheon feedback: "+trunc(title, 60))

		// Fire-and-forget delivery to the Veratheon feedback API.
		s.dispatchFeedbackAsync(report)

		updated := mergeFeedbackLists([]FeedbackReport{report}, existing)
		msg := fmt.Sprintf(
			"Submitted Veratheon feedback %s (%s, queued fire-and-forget).\n\n%s",
			report.ID,
			formatWhen(report.CreatedAt),
			formatFeedbackList(updated, "All currently submitted Veratheon feedback:"),
		)
		return msg, false, nil

	default:
		return "", false, obs.E(obs.BadRequest, fmt.Sprintf("feedback has no op %q. Valid ops: create, list, help.", op), nil)
	}
}

func (s *Server) dispatchFeedbackAsync(report FeedbackReport) {
	endpoint, hostToken, enabled := s.feedbackEndpoint()
	if !enabled || endpoint == "" {
		return
	}
	payload, err := json.Marshal(report)
	if err != nil {
		return
	}
	client := s.feedbackHTTPClient(8 * time.Second)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
		if err != nil {
			return
		}
		req.Header.Set("Content-Type", "application/json")
		if hostToken != "" {
			req.Header.Set("Authorization", "Bearer "+hostToken)
		}
		resp, err := client.Do(req)
		if err != nil {
			return
		}
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		_ = resp.Body.Close()
	}()
}

func (s *Server) mergedFeedback(ctx context.Context) []FeedbackReport {
	local := s.loadLocalFeedback()
	remote := s.fetchRemoteFeedback(ctx)
	return mergeFeedbackLists(remote, local)
}

func (s *Server) fetchRemoteFeedback(ctx context.Context) []FeedbackReport {
	endpoint, hostToken, enabled := s.feedbackEndpoint()
	if !enabled || endpoint == "" {
		return nil
	}
	rctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(rctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil
	}
	if hostToken != "" {
		req.Header.Set("Authorization", "Bearer "+hostToken)
	}
	resp, err := s.feedbackHTTPClient(3 * time.Second).Do(req)
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil
	}
	var out struct {
		Reports []FeedbackReport `json:"reports"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 128*1024)).Decode(&out); err != nil {
		return nil
	}
	return out.Reports
}

func (s *Server) loadLocalFeedback() []FeedbackReport {
	feedbackMu.Lock()
	defer feedbackMu.Unlock()
	var disk feedbackDisk
	if err := hostcfg.ReadJSON(s.app.ConfigDir(), feedbackFile, &disk); err != nil {
		return nil
	}
	return disk.Reports
}

func (s *Server) saveLocalFeedback(r FeedbackReport) {
	feedbackMu.Lock()
	defer feedbackMu.Unlock()
	var disk feedbackDisk
	_ = hostcfg.ReadJSON(s.app.ConfigDir(), feedbackFile, &disk)
	disk.Reports = append([]FeedbackReport{r}, disk.Reports...)
	if len(disk.Reports) > 200 {
		disk.Reports = disk.Reports[:200]
	}
	if err := hostcfg.WriteJSON(s.app.ConfigDir(), feedbackFile, disk); err == nil {
		_ = os.Chmod(filepath.Join(s.app.ConfigDir(), feedbackFile), 0o600)
	}
}

func mergeFeedbackLists(primary, secondary []FeedbackReport) []FeedbackReport {
	seen := map[string]bool{}
	var out []FeedbackReport
	for _, list := range [][]FeedbackReport{primary, secondary} {
		for _, r := range list {
			if r.ID == "" || seen[r.ID] {
				continue
			}
			seen[r.ID] = true
			out = append(out, r)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		ti, oki := parseTime(out[i].CreatedAt)
		tj, okj := parseTime(out[j].CreatedAt)
		if oki && okj {
			return ti.After(tj)
		}
		return out[i].CreatedAt > out[j].CreatedAt
	})
	if len(out) > 50 {
		out = out[:50]
	}
	return out
}

func looksLikeSecret(fields ...string) bool {
	for _, f := range fields {
		for _, re := range secretPatterns {
			if re.MatchString(f) {
				return true
			}
		}
	}
	return false
}

func significantWords(s string) map[string]bool {
	words := wordRe.FindAllString(strings.ToLower(s), -1)
	out := map[string]bool{}
	for _, w := range words {
		if len(w) >= 3 && !stopWords[w] {
			out[w] = true
		}
	}
	return out
}

func findDuplicateFeedback(title string, existing []FeedbackReport) *FeedbackReport {
	norm := strings.ToLower(strings.TrimSpace(title))
	want := significantWords(title)
	for i := range existing {
		r := &existing[i]
		if strings.ToLower(strings.TrimSpace(r.Title)) == norm {
			return r
		}
		if len(want) < 2 {
			continue
		}
		have := significantWords(r.Title)
		if len(have) < 2 {
			continue
		}
		allIn := true
		for w := range want {
			if !have[w] {
				allIn = false
				break
			}
		}
		if allIn {
			return r
		}
	}
	return nil
}

func formatFeedbackList(reports []FeedbackReport, heading string) string {
	if len(reports) == 0 {
		return heading + "\n  (none submitted yet)"
	}
	var b strings.Builder
	b.WriteString(heading)
	for _, r := range reports {
		id, _ := agenthub.CleanText(r.ID, 64, false)
		kind, _ := agenthub.CleanText(r.Kind, 24, false)
		if kind == "" {
			kind = "bug"
		}
		area, _ := agenthub.CleanText(r.Area, 24, false)
		status, _ := agenthub.CleanText(r.Status, 24, false)
		title, _ := agenthub.CleanText(r.Title, 160, false)
		meta := kind
		if area != "" {
			meta += "/" + area
		}
		if status != "" && status != "open" {
			meta += " · " + status
		}
		b.WriteString(fmt.Sprintf("\n  - [%s] (%s · %s) %s", id, meta, formatWhen(r.CreatedAt), title))
	}
	return b.String()
}

func parseTime(raw string) (time.Time, bool) {
	if t, err := time.Parse(time.RFC3339, raw); err == nil {
		return t, true
	}
	if t, err := time.Parse(time.RFC3339Nano, raw); err == nil {
		return t, true
	}
	return time.Time{}, false
}

func formatWhen(raw string) string {
	t, ok := parseTime(raw)
	if !ok {
		clean, _ := agenthub.CleanText(raw, 40, false)
		return clean
	}
	utc := t.UTC().Format("2006-01-02 15:04 UTC")
	d := time.Since(t)
	if d < 0 {
		d = 0
	}
	switch {
	case d < time.Minute:
		return utc + ", just now"
	case d < time.Hour:
		return fmt.Sprintf("%s, %dm ago", utc, int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%s, %dh ago", utc, int(d.Hours()))
	default:
		return fmt.Sprintf("%s, %dd ago", utc, int(d.Hours()/24))
	}
}

func newFeedbackID() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return "fb_" + hex.EncodeToString(b[:])
}
