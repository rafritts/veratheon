package enter

import (
	"context"
	"fmt"
	"strings"

	"github.com/rafritts/veratheon/internal/guide"
	"github.com/rafritts/veratheon/internal/mcp/answer"
	"github.com/rafritts/veratheon/internal/mcp/verb"
	"github.com/rafritts/veratheon/internal/obs"
	"github.com/rafritts/veratheon/internal/sqlite"
	"github.com/rafritts/veratheon/internal/workspace"
)

func (e *enter) guideOp() verb.Op {
	return verb.Op{
		Name:    "guide",
		Summary: "The workspace guide for Tyrant. topic= gives a chapter: " + strings.Join(guide.TopicNames(), ", ") + ".",
		Args: []verb.Arg{
			{Name: "topic", Type: verb.String, Summary: "A chapter: moving-in (bringing existing data in), settings (name, slug, archiving, deletion), issues, work (queues) or limits (every limit you can meet)."},
		},
		Build: func(args verb.Args) (verb.Work, error) {
			topic, err := args.String("topic")
			if err != nil {
				return verb.Work{}, err
			}
			topic = strings.TrimSpace(topic)
			if topic != "" {
				if _, ok := guide.Topic(topic); !ok {
					return verb.Work{}, obs.Ef(obs.BadRequest, nil, "argument topic must be one of %s", strings.Join(guide.TopicNames(), ", "))
				}
			}
			return verb.Work{Run: func(ctx context.Context, tx *workspace.Tx) (answer.Answer, error) {
				next := append([]answer.Call{answer.C("enter", "briefing")}, e.helpCalls()...)
				if topic == "" {
					return answer.Answer{Body: guide.Main().Text, Next: next}, nil
				}
				d, _ := guide.Topic(topic)
				body := d.Text
				if topic == "limits" {
					here, err := thisWorkspace(ctx, tx)
					if err != nil {
						return answer.Answer{}, err
					}
					body += "\n\n" + here
				}
				return answer.Answer{Body: body, Next: append([]answer.Call{answer.C("enter", "guide")}, next...)}, nil
			}}, nil
		},
	}
}

func thisWorkspace(ctx context.Context, tx *workspace.Tx) (string, error) {
	var b strings.Builder
	b.WriteString("## This workspace\n\n")
	used, _, err := sqlite.Size(ctx, tx.Conn)
	if err != nil {
		return "", err
	}
	fmt.Fprintf(&b, "- the workspace file is %s now.\n", size(used))
	return strings.TrimRight(b.String(), "\n"), nil
}

func size(n int64) string {
	switch {
	case n >= 1<<30:
		return fmt.Sprintf("%.1f GB", float64(n)/(1<<30))
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.1f KB", float64(n)/(1<<10))
	}
	return fmt.Sprintf("%d B", n)
}
