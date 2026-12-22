// Package plans is what a workspace's plan and account state allow
// (ARCHITECTURE.md section 9, VERATHEON_APP.md sections 6 and 9). The
// service asks Supabase for the plan, caps and status, keeps the answer in
// memory and in the workspace file's v_meta, and enforces it:
//
//   - the caps section 9 lists, all declared in Table: the workspace file's
//     size (SQLite's max_page_count on the working copy), blob bytes, bots
//     and humans;
//   - the account states: active, past_due (bots read-only after a grace
//     period), cancelled (no access but the download), deleting (nothing).
//
// When Supabase cannot be reached the last answer is used, from memory or
// from the file, so bot calls keep working. With no answer at all, nothing
// is refused on account grounds.
package plans

import (
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/demo"
	"github.com/rafritts/veratheon-tyrant/internal/supabase"
)

// Cap names one of a plan's limits.
type Cap string

// The caps ARCHITECTURE.md section 9 lists, and no others.
const (
	FileBytes Cap = "file_bytes"
	BlobBytes Cap = "blob_bytes"
	Bots      Cap = "bots"
	Humans    Cap = "humans"
)

// CapDef is one row of Table.
type CapDef struct {
	Name Cap
	Unit string // "bytes" or "count"
	// Noun is how a sentence to a bot names what is counted.
	Noun string
	// Of reads this cap from a plan's caps.
	Of func(supabase.Caps) int64
	// Enforced says where the service enforces it.
	Enforced string
}

// Table is every cap, in the order the human sees them.
var Table = []CapDef{
	{Name: FileBytes, Unit: "bytes", Noun: "the workspace file", Of: func(c supabase.Caps) int64 { return c.MaxFileBytes },
		Enforced: "SQLite max_page_count on the working copy, around every op"},
	{Name: BlobBytes, Unit: "bytes", Noun: "the workspace's blobs", Of: func(c supabase.Caps) int64 { return c.MaxBlobBytes },
		Enforced: "before blob bytes are stored or an upload address is issued"},
	{Name: Bots, Unit: "count", Noun: "bots and guests", Of: func(c supabase.Caps) int64 { return int64(c.MaxBots) },
		Enforced: "when a one-time code makes a new bot or guest"},
	{Name: Humans, Unit: "count", Noun: "humans", Of: func(c supabase.Caps) int64 { return int64(c.MaxHumans) },
		Enforced: "on every call of a human, by their seat among the organization's members (owners first, then members, by when they joined)"},
}

// Def returns the row of Table for a cap.
func Def(c Cap) CapDef {
	for _, d := range Table {
		if d.Name == c {
			return d
		}
	}
	panic("plans: unknown cap " + string(c))
}

// Answer is what is known of one workspace's account.
type Answer struct {
	// Known is false when Supabase has never answered and the file holds
	// no earlier answer. Nothing is refused on account grounds then.
	Known  bool   `json:"-"`
	Plan   string `json:"plan"`
	Status string `json:"status"`
	// Caps are the plan's; nil when the workspace has no plan.
	Caps *supabase.Caps `json:"caps"`
	// NoPlanCaps are, for a workspace with no plan, the service's caps for
	// one then (Config.Default), kept in the file so a bot reading it sees
	// what it is held to; nil when there is a plan or no default is set.
	NoPlanCaps        *supabase.Caps `json:"no_plan_caps,omitempty"`
	DeleteRequestedAt *time.Time     `json:"delete_requested_at"`
	PastDueSince      *time.Time     `json:"past_due_since"`
	// Demo is the demo's times while the workspace is a demo.
	Demo *demo.State `json:"demo,omitempty"`
	// Members is how many people the workspace's organization has: what
	// its cap on humans counts.
	Members int `json:"members"`
	// CheckedAt is when Supabase gave this answer.
	CheckedAt time.Time `json:"checked_at"`
}

func answerOf(ps supabase.PlanStatus, at time.Time) Answer {
	return Answer{Known: true, Plan: ps.Plan, Status: ps.Status, Caps: ps.Caps,
		DeleteRequestedAt: ps.DeleteRequestedAt, PastDueSince: ps.PastDueSince, Demo: ps.Demo, Members: ps.Members, CheckedAt: at}
}

// Limits are the caps in force: the plan's, or Config.Default for a
// workspace with no plan. A limit of 0 or less is no limit.
type Limits map[Cap]int64

// Limits are the caps in force for an answer.
func (b *Book) Limits(a Answer) Limits {
	caps := b.cfg.Default
	if a.Caps != nil {
		caps = *a.Caps
	}
	out := Limits{}
	for _, d := range Table {
		out[d.Name] = d.Of(caps)
	}
	return out
}
