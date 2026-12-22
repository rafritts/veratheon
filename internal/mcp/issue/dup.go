package issue

import (
	"context"
	"database/sql"
	"math"
	"regexp"
	"sort"

	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/refs"
	"github.com/rafritts/veratheon-tyrant/internal/search"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// The duplicate check at open compares the new title with the title of
// every issue still active, word by word, as find reads words (folded,
// inflections joined, stop-words dropped). Each word is weighed by its
// rarity in the search index: a word most items hold ("data", "report", a
// team's stock words) says little about whether two titles mean the same
// thing, so it does not count as significant. An issue that shares most
// of the weight is a likely duplicate, and stops the open before anything
// is written, unless duplicate_ok=true. One that cites what the new issue
// cites (cites.go) does not stop it: the answer warns of it after the
// write. Refusing on a shared citation turned away three issues in five
// that were no repeat.

const (
	// dupFloor and dupShare: a word held by more than one index item in
	// dupShare (and more than dupFloor) is common. As find's commonAt.
	dupFloor = 50
	dupShare = 20
	// dupWarn is the share of the new title's weight an active issue must
	// hold to be listed as a likely duplicate.
	dupWarn = 0.5
	// dupShown is the most likely duplicates an answer lists.
	dupShown = 3
)

// Likely is an active issue whose title may say the same thing.
type Likely struct {
	Issue  store.Issue
	Shared []string // the new title's significant words it holds
	Share  float64  // of the new title's weight
	All    bool     // it holds every significant word
}

// titleWord is one distinct word of a title with its weight.
type titleWord struct {
	word, key   string
	weight      float64
	significant bool
}

// LikelyDuplicates is the active issues whose titles hold most of title's
// weight, most similar first, at most dupShown.
func LikelyDuplicates(ctx context.Context, conn *sql.Conn, title string) ([]Likely, error) {
	words, err := weigh(ctx, conn, title)
	if err != nil || len(words) == 0 {
		return nil, err
	}
	total, significant := 0.0, 0
	for _, w := range words {
		total += w.weight
		if w.significant {
			significant++
		}
	}
	if significant == 0 || total == 0 {
		return nil, nil
	}
	active, _, err := store.ListIssues(ctx, conn, store.IssueFilter{Statuses: []string{store.IssueOpen, store.IssueInProgress, store.IssueBlocked}})
	if err != nil {
		return nil, err
	}
	var out []Likely
	for _, i := range active {
		keys := map[string]bool{}
		for _, w := range search.Words(i.Title) {
			keys[search.Key(w)] = true
		}
		l := Likely{Issue: i, All: true}
		held := 0.0
		for _, w := range words {
			switch {
			case keys[w.key]:
				held += w.weight
				if w.significant {
					l.Shared = append(l.Shared, w.word)
				}
			case w.significant:
				l.All = false
			}
		}
		l.Share = held / total
		if namesAnotherRecord(title, i.Title) {
			continue
		}
		if len(l.Shared) > 0 && (l.All || l.Share >= dupWarn) {
			out = append(out, l)
		}
	}
	sort.SliceStable(out, func(a, b int) bool {
		if out[a].All != out[b].All {
			return out[a].All
		}
		return out[a].Share > out[b].Share
	})
	if len(out) > dupShown {
		out = out[:dupShown]
	}
	return out, nil
}

// recordInTitle is a numbered reference in a title: #7, #issues/14,
// #sales_leads/7.
var recordInTitle = regexp.MustCompile(`#[A-Za-z0-9_/-]*[0-9]+`)

// namesAnotherRecord says both titles name numbered records and share
// none: "Malformed phone: Tidewell Bakery (#7 in sales_leads)" is not a
// repeat of "Malformed phone: Greywater Removals (#6 in sales_leads)",
// though a team's naming Convention gives them most of their words, and
// a bot filing one issue per faulty row was refused each time as a repeat.
func namesAnotherRecord(a, b string) bool {
	in := map[string]bool{}
	for _, r := range recordInTitle.FindAllString(a, -1) {
		in[r] = true
	}
	theirs := recordInTitle.FindAllString(b, -1)
	if len(in) == 0 || len(theirs) == 0 {
		return false
	}
	for _, r := range theirs {
		if in[r] {
			return false
		}
	}
	return true
}

// duplicates is the title matches, then the shared-citation matches not
// already among them.
func duplicates(ctx context.Context, tx *workspace.Tx, title string, found []refs.Target) ([]Likely, []Citing, error) {
	likely, err := LikelyDuplicates(ctx, tx.Conn, title)
	if err != nil {
		return nil, nil, err
	}
	listed := map[int64]bool{}
	for _, l := range likely {
		listed[l.Issue.ID] = true
	}
	citing, err := SharedCitations(ctx, tx, found, listed)
	if err != nil {
		return nil, nil, err
	}
	return likely, otherRecords(title, citing), nil
}

// otherRecords drops the citing issues whose titles name other records
// than title does. Issues about rows #5 and #7 both cited
// the checklist they failed, and the second was taken for a repeat of the
// first. Titles that name different records settle it, as they do for
// words.
func otherRecords(title string, citing []Citing) []Citing {
	kept := citing[:0]
	for _, c := range citing {
		if !namesAnotherRecord(title, c.Issue.Title) {
			kept = append(kept, c)
		}
	}
	return kept
}

// weigh is title's distinct words, stop-words left out, each weighed by
// its rarity in the index.
func weigh(ctx context.Context, conn *sql.Conn, title string) ([]titleWord, error) {
	counts, err := store.SearchEntryCounts(ctx, conn)
	if err != nil {
		return nil, err
	}
	n := 0
	for _, c := range counts {
		n += c
	}
	common := max(dupFloor, n/dupShare)
	seen := map[string]bool{}
	var out []titleWord
	for _, w := range search.Words(title) {
		k := search.Key(w)
		if search.IsStop(w) || len(w) < 2 || seen[k] {
			continue
		}
		seen[k] = true
		df, err := docFrequency(ctx, conn, w)
		if err != nil {
			return nil, err
		}
		weight := rarity(n, df)
		significant := df <= common
		if !significant {
			weight *= 0.25
		}
		out = append(out, titleWord{word: w, key: k, weight: weight, significant: significant})
	}
	return out, nil
}

// rarity is a word's inverse document frequency; a word no item holds yet
// counts as held by one.
func rarity(n, df int) float64 {
	df = max(df, 1)
	n = max(n, df)
	return math.Log(1 + (float64(n)-float64(df)+0.5)/(float64(df)+0.5))
}

// docFrequency is how many index items hold the word.
func docFrequency(ctx context.Context, conn *sql.Conn, w string) (int, error) {
	var df int
	err := conn.QueryRowContext(ctx, `SELECT coalesce((SELECT doc FROM `+store.VocabItems+` WHERE term = ?), 0)`, w).Scan(&df)
	if err != nil {
		return 0, obs.E(obs.Internal, "read word frequency", err)
	}
	return df, nil
}
