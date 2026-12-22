package plans

import (
	"fmt"
	"strconv"
)

// CapError is what stood in the way when a cap refused a change. It is the
// cause inside an *obs.Error with code obs.SizeCap or obs.PlanCap, and
// gives the bot its sentence (answer.Sayer): what the cap is and how full
// the workspace is. Counts and sizes only.
type CapError struct {
	Cap    Cap
	Used   int64 // bytes or count in use
	Limit  int64
	Adding int64 // what the refused change would have added, when known
	// NoPlan is set when the workspace has no plan and the cap is the
	// service's for such a workspace (the Starter plan's caps, hosted).
	NoPlan bool
}

func (e *CapError) Error() string {
	return fmt.Sprintf("%s cap: %d used of %d, adding %d", e.Cap, e.Used, e.Limit, e.Adding)
}

// Say is the refusal's sentence.
func (e *CapError) Say() string {
	ask := "or ask the human to move the workspace to a larger plan, then send the call again."
	whose := "its plan"
	if e.NoPlan {
		// No plan to move from: nothing here may promise one can be bought.
		ask = "or tell the human: a workspace with no plan is held to the Starter plan's caps until it has a plan of its own."
		whose = "a workspace with no plan"
	}
	switch e.Cap {
	case FileBytes:
		if e.Used*10 < e.Limit*9 {
			// Used is the file before the change, which was taken back:
			// the change itself needed more than the rest of the cap.
			return fmt.Sprintf("This change would take the workspace past its size cap: the file is %s of its %s cap (%s), "+
				"and the change needed more than the %s left. A change's rows are written twice, once in the table and once "+
				"in its row history, and a load or an SQL file grows the file by two to three times the size of what it adds. "+
				"Nothing was changed; reads and deletes still work. Make the change in smaller parts, remove something no longer needed, %s",
				Bytes(e.Used), Bytes(e.Limit), percent(e.Used, e.Limit), Bytes(e.Limit-e.Used), ask)
		}
		return fmt.Sprintf("The workspace is at its size cap: the file is %s of its %s cap (%s). "+
			"Reads and deletes still work. Remove something no longer needed, %s",
			Bytes(e.Used), Bytes(e.Limit), percent(e.Used, e.Limit), ask)
	case BlobBytes:
		if e.Limit == 0 {
			return "This workspace's plan holds no docs, so nothing was stored. Keep the text in a note or the data in a table, " + ask
		}
		return fmt.Sprintf("The workspace's blobs are at their cap: %s stored of %s (%s), and this would add %s. "+
			"Nothing was stored. Remove docs no longer needed, %s",
			Bytes(e.Used), Bytes(e.Limit), percent(e.Used, e.Limit), Bytes(e.Adding), ask)
	default:
		return fmt.Sprintf("The workspace already has %d bots and guests, the most %s allows (%d). "+
			"Nothing was changed. The human or the Chief of Staff can evict one, %s", e.Used, whose, e.Limit, ask)
	}
}

// SeatError is a human past the workspace's cap on humans. The cap counts
// the members of the workspace's organization, who all reach every one of
// its workspaces; when the plan allows fewer, the first Limit seats (owners
// first, then members, each by when they joined) are let in and the rest
// refused, so the earliest owner is never the one shut out. It is the cause
// inside an *obs.Error with code obs.HumansCap, and says so to the human,
// who is the only caller it is met by.
type SeatError struct {
	Seat, Members int
	Limit         int64
	NoPlan        bool
}

func (e *SeatError) Error() string {
	return fmt.Sprintf("humans cap: seat %d of %d members, cap %d", e.Seat, e.Members, e.Limit)
}

// Say is the refusal's sentence.
func (e *SeatError) Say() string {
	whose, after := "This workspace's plan", "An owner of the organization can make room by removing a member, or move the workspace to a plan with more humans."
	if e.NoPlan {
		whose = "A workspace with no plan"
		after = "An owner of the organization can make room by removing a member. A workspace with no plan is held to the Starter plan's caps until it has a plan of its own."
	}
	return fmt.Sprintf("%s lets in %s, and its organization has %s. Places go to owners first, then members, "+
		"each in the order they joined, and you are number %d, so this workspace is closed to you. "+
		"Nothing was shown or changed. %s", whose, count(e.Limit, "human"), count(int64(e.Members), "member"), e.Seat, after)
}

func count(n int64, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return strconv.FormatInt(n, 10) + " " + noun + "s"
}

// Bytes writes a size the way the human and the bots are shown it: 1 kB
// is 1000 bytes.
func Bytes(n int64) string {
	const unit = 1000
	if n < unit {
		return strconv.FormatInt(n, 10) + " B"
	}
	div, exp := int64(unit), 0
	for m := n / unit; m >= unit; m /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %cB", float64(n)/float64(div), "kMGTPE"[exp])
}

func percent(used, limit int64) string {
	if limit <= 0 {
		return "no cap"
	}
	return strconv.FormatInt(used*100/limit, 10) + "%"
}
