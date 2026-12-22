package enter

import (
	"context"

	"github.com/rafritts/veratheon-tyrant/internal/grants"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/desk"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// fileWants files each Grant an agent asked for with its code as a desk
// request in its name, and returns them as "d3 write on finance/". They
// are not given at once (VERATHEON_APP.md section 4, "One-time codes").
func fileWants(ctx context.Context, tx *workspace.Tx, principalID string, r request) ([]string, error) {
	out := make([]string, 0, len(r.wants))
	for _, w := range r.wants {
		w := w
		if on, err := grants.Resolve(ctx, tx.Conn, w.On); err == nil {
			w.On = on
		}
		id, err := desk.File(ctx, tx, principalID, "I need the Grant for "+w.String()+" (asked for when I requested my PAT)", r.reason, &w)
		if err != nil {
			return nil, err
		}
		out = append(out, desk.Ref(id)+" "+w.String())
	}
	return out, nil
}
