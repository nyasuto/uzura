package js

import (
	"time"

	"github.com/dop251/goja"
)

// timerEntry is one scheduled setTimeout or setInterval callback.
type timerEntry struct {
	id       int
	callback goja.Callable
	args     []goja.Value
	fireAt   time.Time
	interval time.Duration
	cleared  bool
	index    int
}

// timerHeap orders timers by the time they are due (container/heap).
type timerHeap []*timerEntry

func (h timerHeap) Len() int { return len(h) }

func (h timerHeap) Less(i, j int) bool {
	if h[i].fireAt.Equal(h[j].fireAt) {
		return h[i].id < h[j].id
	}
	return h[i].fireAt.Before(h[j].fireAt)
}

func (h timerHeap) Swap(i, j int) {
	h[i], h[j] = h[j], h[i]
	h[i].index = i
	h[j].index = j
}

func (h *timerHeap) Push(x interface{}) {
	e, _ := x.(*timerEntry)
	e.index = len(*h)
	*h = append(*h, e)
}

func (h *timerHeap) Pop() interface{} {
	old := *h
	n := len(old)
	e := old[n-1]
	old[n-1] = nil
	e.index = -1
	*h = old[:n-1]
	return e
}
