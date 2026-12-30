package unified

import (
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/rafritts/veratheon/internal/app"
)

const (
	feedbackRateLimit  = 5
	feedbackRateWindow = time.Minute
)

var secretPatterns = []*regexp.Regexp{
	regexp.MustCompile(`-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----`),
	regexp.MustCompile(`\b(?:ghp|gho|ghu|ghs|ghr|glpat)_[A-Za-z0-9_-]{20,}\b`),
	regexp.MustCompile(`\b(?:github_pat|sbp|sb_secret)_[A-Za-z0-9_]{16,}\b`),
	regexp.MustCompile(`\b(?:sk-(?:proj-|ant-|live-|test-)?|vth_(?:host|brw)_)[A-Za-z0-9_-]{16,}\b`),
	regexp.MustCompile(`\btskey-[A-Za-z0-9_-]{16,}\b`),
	regexp.MustCompile(`\b(?:AKIA|ASIA)[0-9A-Z]{16}\b|\bAIza[0-9A-Za-z_-]{35}\b`),
	regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}\b`),
	regexp.MustCompile(`\bxox[baprs]-[A-Za-z0-9-]{10,}\b|://[^\s:@/]+:[^\s@/]+@`),
	regexp.MustCompile(`(?i)\b(?:authorization:\s*)?bearer\s+\S{12,}|/(?:Users|home)/[A-Za-z0-9._-]+/`),
}

type feedbackLimiter struct {
	mu    sync.Mutex
	times []time.Time
}

func (l *feedbackLimiter) allow() bool {
	now := time.Now()
	cutoff := now.Add(-feedbackRateWindow)
	l.mu.Lock()
	defer l.mu.Unlock()
	kept := l.times[:0]
	for _, ts := range l.times {
		if ts.After(cutoff) {
			kept = append(kept, ts)
		}
	}
	if len(kept) >= feedbackRateLimit {
		l.times = kept
		return false
	}
	l.times = append(kept, now)
	return true
}

func (s *Server) containsLiveSecret(fields ...string) bool {
	if looksLikeSecret(fields...) {
		return true
	}
	var live []string
	if len(s.hostToken) >= 12 {
		live = append(live, s.hostToken)
	}
	if cfg, ok := app.LoadCloudConfig(s.app.ConfigDir()); ok {
		if len(cfg.Token) >= 12 {
			live = append(live, cfg.Token)
		}
		if len(cfg.BrowserToken) >= 12 {
			live = append(live, cfg.BrowserToken)
		}
	}
	for _, f := range fields {
		for _, tok := range live {
			if strings.Contains(f, tok) {
				return true
			}
		}
	}
	return false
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
