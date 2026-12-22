// Package demo is what a demo workspace is (ARCHITECTURE.md section 9,
// "Demo workspaces"): an ordinary workspace on the plan demo whose content
// is deleted 15 minutes after its first bot call, or 30 once the Chief of
// Staff extends it, or a day after it was made when no bot calls. Supabase
// keeps the times (VERATHEON_SUPABASE.md §3); this package reads them, says
// whether the demo is over, and words what bots are told.
package demo

import (
	"context"
	"time"
)

// The lengths Supabase's demo_clock(), demo_extension() and
// demo_unused_life() also hold.
const (
	Clock      = 15 * time.Minute
	Extension  = 15 * time.Minute
	UnusedLife = 24 * time.Hour
	// PurgeGrace is how long after the end the content is left before it
	// is purged, so a write that passed the gate just before the deadline
	// has finished uploading by then.
	PurgeGrace = time.Minute
)

// Plan is the demo plan's name.
const Plan = "demo"

// State is one demo's times, as Supabase holds them.
type State struct {
	Seeded      bool
	MadeAt      time.Time
	FirstCallAt *time.Time
	EndsAt      *time.Time
	ExtendedAt  *time.Time
	// EndedAt is when its content was purged.
	EndedAt *time.Time
}

// Started reports whether a bot has called, which starts the clock.
func (s State) Started() bool { return s.EndsAt != nil }

// Extended reports whether the one extension was used.
func (s State) Extended() bool { return s.ExtendedAt != nil }

// DeletesAt is when the content is deleted: the clock's end, or a day after
// the demo was made while no bot has called.
func (s State) DeletesAt() time.Time {
	if s.EndsAt != nil {
		return *s.EndsAt
	}
	return s.MadeAt.Add(UnusedLife)
}

// Over reports whether the demo has ended at now: its content was purged,
// or its time ran out.
func (s State) Over(now time.Time) bool {
	return s.EndedAt != nil || !now.Before(s.DeletesAt())
}

// Due reports whether the demo's content should be purged at now.
func (s State) Due(now time.Time) bool {
	return s.EndedAt == nil && !now.Before(s.DeletesAt().Add(PurgeGrace))
}

type ctxKey struct{}

// With carries a demo's state to the op that runs in ctx, so the briefing
// and the demo's ops read the answer the account gate acted on.
func With(ctx context.Context, s State) context.Context { return context.WithValue(ctx, ctxKey{}, s) }

// From is the demo state With put in ctx; false when the workspace is not
// a demo.
func From(ctx context.Context) (State, bool) {
	s, ok := ctx.Value(ctxKey{}).(State)
	return s, ok
}

// Stamp is a time as a demo's notices say it: UTC, to the minute.
func Stamp(t time.Time) string { return t.UTC().Format("2006-01-02 15:04 UTC") }
