package sessions

import (
	"context"
	"strconv"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/mux/tmux"
)

const (
	defaultHistoryPage = 300
	maxHistoryPage     = 500
)

// HistoryPage is one page of older ANSI scrollback rows returned by CaptureHistory.
type HistoryPage struct {
	Lines      []string `json:"lines"`
	Total      int      `json:"total"`
	Before     int      `json:"before"`
	NextBefore int      `json:"nextBefore"`
	HasMore    bool     `json:"hasMore"`
}

// CaptureHistory returns up to `limit` physical scrollback rows immediately older
// than `before` rows back from the bottom of the active pane's scrollback.
// For example, before=150, limit=300 captures tmux rows [-450, -151].
func (s *Store) CaptureHistory(ctx context.Context, id string, before, limit int) (HistoryPage, error) {
	if before < 0 {
		before = 0
	}
	if limit <= 0 {
		limit = defaultHistoryPage
	}
	if limit > maxHistoryPage {
		limit = maxHistoryPage
	}

	rawTotal, err := s.tmux.Run(ctx, []string{"display-message", "-p", "-t", id, "#{history_size}"}, tmux.RunOpts{})
	if err != nil {
		return HistoryPage{}, &Error{Status: 404, Message: "That session no longer exists"}
	}
	total, _ := strconv.Atoi(strings.TrimSpace(rawTotal))
	if total <= 0 || before >= total {
		return HistoryPage{
			Lines:      []string{},
			Total:      total,
			Before:     before,
			NextBefore: min(total, before),
			HasMore:    false,
		}, nil
	}

	end := -(before + 1)
	nextBefore := min(total, before+limit)
	start := -nextBefore

	out, err := s.tmux.Run(ctx, []string{
		"capture-pane", "-p", "-e",
		"-S", strconv.Itoa(start),
		"-E", strconv.Itoa(end),
		"-t", id,
	}, tmux.RunOpts{})
	if err != nil {
		return HistoryPage{}, &Error{Status: 404, Message: "That session no longer exists"}
	}

	out = strings.TrimSuffix(out, "\n")
	lines := []string{}
	if out != "" || nextBefore > before {
		lines = strings.Split(out, "\n")
	}
	want := nextBefore - before
	if len(lines) > want {
		lines = lines[len(lines)-want:]
	}

	return HistoryPage{
		Lines:      lines,
		Total:      total,
		Before:     before,
		NextBefore: nextBefore,
		HasMore:    nextBefore < total,
	}, nil
}
