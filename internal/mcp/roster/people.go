// Package roster names a workspace's principals for one call: by id, by
// name, and as "you".
package roster

import (
	"context"
	"sort"
	"strings"

	"github.com/rafritts/veratheon/internal/store"
	"github.com/rafritts/veratheon/internal/workspace"
)

// People names principals by id for one call. It loads them once.
type People struct {
	byID   map[string]store.Principal
	sorted []store.Principal
}

// Load reads every principal.
func Load(ctx context.Context, tx *workspace.Tx) (*People, error) {
	ps, err := store.Principals(ctx, tx.Conn)
	if err != nil {
		return nil, err
	}
	sort.Slice(ps, func(i, j int) bool { return ps[i].Name < ps[j].Name })
	p := &People{byID: make(map[string]store.Principal, len(ps)), sorted: ps}
	for _, x := range ps {
		p.byID[x.ID] = x
	}
	return p, nil
}

// Name is the principal's name, or a plain statement that it is unknown.
func (p *People) Name(id string) string {
	if x, ok := p.byID[id]; ok {
		return x.Name
	}
	return "someone no longer recorded"
}

// All is every principal, by name.
func (p *People) All() []store.Principal { return p.sorted }

// ByName finds a principal by name, ignoring case as the file does.
func (p *People) ByName(name string) (store.Principal, bool) {
	for _, x := range p.sorted {
		if strings.EqualFold(x.Name, name) {
			return x, true
		}
	}
	return store.Principal{}, false
}

// Who is "you" for the caller and the name for anyone else.
func (p *People) Who(tx *workspace.Tx, id string) string {
	if id == tx.Caller.ID {
		return "you"
	}
	return p.Name(id)
}
