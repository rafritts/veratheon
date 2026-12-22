package plans

import "time"

// Usage is a workspace's account and how full it is against each cap, as
// the human's billing page shows it.
type Usage struct {
	Plan              *string    `json:"plan"`
	Status            string     `json:"status"`
	DeleteRequestedAt *time.Time `json:"delete_requested_at"`
	PastDueSince      *time.Time `json:"past_due_since"`
	BotsReadOnly      bool       `json:"bots_read_only"`
	// CheckedAt is when Supabase gave the answer in use; nil when it never
	// has. Stale says it is older than two refresh intervals.
	CheckedAt *time.Time `json:"checked_at"`
	Stale     bool       `json:"stale"`
	Caps      []CapUsage `json:"caps"`
}

// CapUsage is one cap: its limit (nil for none) and what is in use.
type CapUsage struct {
	Name  Cap    `json:"name"`
	Unit  string `json:"unit"`
	Limit *int64 `json:"limit"`
	Used  int64  `json:"used"`
}

// Report puts an answer and what is in use together, in Table's order.
func (b *Book) Report(a Answer, used map[Cap]int64) Usage {
	u := Usage{Status: a.Status, DeleteRequestedAt: a.DeleteRequestedAt, PastDueSince: a.PastDueSince,
		BotsReadOnly: b.BotsReadOnly(a), Stale: !a.Known || b.cfg.Now().Sub(a.CheckedAt) > 2*b.cfg.Refresh}
	if a.Plan != "" {
		p := a.Plan
		u.Plan = &p
	}
	if !a.CheckedAt.IsZero() {
		t := a.CheckedAt
		u.CheckedAt = &t
	}
	limits := b.Limits(a)
	for _, d := range Table {
		c := CapUsage{Name: d.Name, Unit: d.Unit, Used: used[d.Name]}
		if l := limits[d.Name]; l > 0 && a.Known {
			c.Limit = &l
		}
		u.Caps = append(u.Caps, c)
	}
	return u
}
