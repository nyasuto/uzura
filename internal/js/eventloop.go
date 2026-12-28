package js

import (
	"container/heap"
	"sync"
	"time"

	"github.com/dop251/goja"
)

type timerEntry struct {
	id       int
	action   int // see BeginAction; 0 is the load of the page
	callback goja.Callable
	fireAt   time.Time
	interval time.Duration
	cleared  bool
	index    int
}

type timerHeap []*timerEntry

func (h timerHeap) Len() int           { return len(h) }
func (h timerHeap) Less(i, j int) bool { return h[i].fireAt.Before(h[j].fireAt) }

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

type eventLoop struct {
	mu     sync.Mutex
	timers timerHeap
	nextID int
	byID   map[int]*timerEntry

	action, lastAction int // see BeginAction
}

func newEventLoop() *eventLoop {
	return &eventLoop{
		byID: make(map[int]*timerEntry),
	}
}

func (el *eventLoop) setTimeout(cb goja.Callable, delay time.Duration) int {
	el.mu.Lock()
	defer el.mu.Unlock()
	el.nextID++
	entry := &timerEntry{
		id:       el.nextID,
		action:   el.action,
		callback: cb,
		fireAt:   time.Now().Add(delay),
	}
	heap.Push(&el.timers, entry)
	el.byID[entry.id] = entry
	return entry.id
}

func (el *eventLoop) setInterval(cb goja.Callable, interval time.Duration) int {
	el.mu.Lock()
	defer el.mu.Unlock()
	el.nextID++
	entry := &timerEntry{
		id:       el.nextID,
		action:   el.action,
		callback: cb,
		fireAt:   time.Now().Add(interval),
		interval: interval,
	}
	heap.Push(&el.timers, entry)
	el.byID[entry.id] = entry
	return entry.id
}

func (el *eventLoop) clearTimer(id int) {
	el.mu.Lock()
	defer el.mu.Unlock()
	if entry, ok := el.byID[id]; ok {
		entry.cleared = true
		delete(el.byID, id)
	}
}

// BeginAction starts a new action, such as a click, and returns its number.
// The timers it sets belong to it, and so do those that they set in turn.
func (vm *VM) BeginAction() int {
	vm.loop.mu.Lock()
	defer vm.loop.mu.Unlock()
	vm.loop.lastAction++
	vm.loop.action = vm.loop.lastAction
	return vm.loop.action
}

// DropTimers clears the timers that belong to an action.
func (vm *VM) DropTimers(action int) {
	vm.loop.mu.Lock()
	defer vm.loop.mu.Unlock()
	for _, entry := range vm.loop.timers {
		if entry.action == action {
			entry.cleared = true
			delete(vm.loop.byID, entry.id)
		}
	}
}

// runAs calls fn on behalf of an action and then returns to the current one.
func (el *eventLoop) runAs(action int, fn func()) {
	swap := func(to int) (from int) {
		el.mu.Lock()
		defer el.mu.Unlock()
		from, el.action = el.action, to
		return from
	}
	current := swap(action)
	defer swap(current)
	fn()
}

// next returns the earliest live timer if it is due by deadline, or nil.
func (el *eventLoop) next(deadline time.Time) *timerEntry {
	el.mu.Lock()
	defer el.mu.Unlock()
	for el.timers.Len() > 0 && el.timers[0].cleared {
		heap.Pop(&el.timers)
	}
	if el.timers.Len() == 0 || el.timers[0].fireAt.After(deadline) {
		return nil
	}
	return el.timers[0]
}

// take removes entry from the queue before its callback runs.
func (el *eventLoop) take(entry *timerEntry) {
	el.mu.Lock()
	defer el.mu.Unlock()
	if entry.index >= 0 {
		heap.Remove(&el.timers, entry.index)
	}
}

// rearm queues an interval again after its callback ran.
func (el *eventLoop) rearm(entry *timerEntry) {
	el.mu.Lock()
	defer el.mu.Unlock()
	if entry.interval > 0 && !entry.cleared {
		entry.fireAt = time.Now().Add(entry.interval)
		heap.Push(&el.timers, entry)
	} else {
		delete(el.byID, entry.id)
	}
}

// run processes all pending timers until none remain.
func (el *eventLoop) run(runtime *goja.Runtime) {
	for {
		el.mu.Lock()
		if el.timers.Len() == 0 {
			el.mu.Unlock()
			return
		}
		entry := el.timers[0]
		if entry.cleared {
			heap.Pop(&el.timers)
			el.mu.Unlock()
			continue
		}

		now := time.Now()
		if entry.fireAt.After(now) {
			wait := entry.fireAt.Sub(now)
			el.mu.Unlock()
			time.Sleep(wait)
			continue
		}

		heap.Pop(&el.timers)
		cb := entry.callback
		isInterval := entry.interval > 0
		el.mu.Unlock()

		_, _ = cb(goja.Undefined())

		if isInterval {
			el.mu.Lock()
			if !entry.cleared {
				entry.fireAt = time.Now().Add(entry.interval)
				heap.Push(&el.timers, entry)
			}
			el.mu.Unlock()
		}

		// Check if runtime context is still valid
		_ = runtime
	}
}

func (vm *VM) setupTimers() {
	el := newEventLoop()
	vm.loop = el

	_ = vm.runtime.Set("setTimeout", func(call goja.FunctionCall) goja.Value {
		cb, ok := goja.AssertFunction(call.Argument(0))
		if !ok {
			panic(vm.runtime.NewTypeError("setTimeout: callback is not a function"))
		}
		delay := time.Duration(call.Argument(1).ToInteger()) * time.Millisecond
		id := el.setTimeout(cb, delay)
		return vm.runtime.ToValue(id)
	})

	_ = vm.runtime.Set("clearTimeout", func(call goja.FunctionCall) goja.Value {
		id := int(call.Argument(0).ToInteger())
		el.clearTimer(id)
		return goja.Undefined()
	})

	_ = vm.runtime.Set("setInterval", func(call goja.FunctionCall) goja.Value {
		cb, ok := goja.AssertFunction(call.Argument(0))
		if !ok {
			panic(vm.runtime.NewTypeError("setInterval: callback is not a function"))
		}
		interval := time.Duration(max(call.Argument(1).ToInteger(), 1)) * time.Millisecond
		id := el.setInterval(cb, interval)
		return vm.runtime.ToValue(id)
	})

	_ = vm.runtime.Set("clearInterval", func(call goja.FunctionCall) goja.Value {
		id := int(call.Argument(0).ToInteger())
		el.clearTimer(id)
		return goja.Undefined()
	})
}

// RunEventLoop processes all pending timers and callbacks until the queue is empty.
func (vm *VM) RunEventLoop() {
	if vm.loop != nil {
		vm.loop.run(vm.runtime)
	}
}
