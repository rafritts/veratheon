package queue

import "github.com/rafritts/veratheon-tyrant/internal/mcp/answer"

// Touched is the Data of a queue create, change or add, and of an item
// requeue or drop, that was not refused: the queue, the items and whether
// the queue was removed, for the human API, which reads them by it on a
// replay too. A drop of items from several queues names the first one's.
type Touched struct {
	Queue   string
	Items   []int64 `json:",omitempty"`
	Removed bool    `json:",omitempty"`
}

// touched gives a, the answer of an op the API drives, t as its Data. A
// refusal is left as it is.
func touched(a answer.Answer, err error, t Touched) (answer.Answer, error) {
	if err != nil || a.Refused() {
		return a, err
	}
	return a.WithData(t)
}
