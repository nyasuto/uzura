package js

import (
	"container/heap"
	"sync"
	"time"

	"github.com/dop251/goja"
)

// eventLoop queues the page code that runs later: timers, and tasks that
// deliver the results of network requests. Its methods are safe for concurrent
// use, but callbacks and tasks must run on the goroutine that owns the VM.
type eventLoop struct {
	mu      sync.Mutex
	timers  timerHeap
	nextID  int
	byID    map[int]*timerEntry
	tasks   []func()
	pending int           // requests whose result has not been queued yet
	changed chan struct{} // closed, and replaced, when there is something new
}

func newEventLoop() *eventLoop {
	return &eventLoop{
		byID:    make(map[int]*timerEntry),
		changed: make(chan struct{}),
	}
}

// notifyLocked wakes everyone who waits on watch. The caller holds el.mu.
func (el *eventLoop) notifyLocked() {
	close(el.changed)
	el.changed = make(chan struct{})
}

func (el *eventLoop) notify() {
	el.mu.Lock()
	defer el.mu.Unlock()
	el.notifyLocked()
}

// watch returns a channel that is closed at the next change. Take it before
// looking at the queue, so that no change is missed in between.
func (el *eventLoop) watch() <-chan struct{} {
	el.mu.Lock()
	defer el.mu.Unlock()
	return el.changed
}

// begin announces a request whose result will arrive through finish.
func (el *eventLoop) begin() {
	el.mu.Lock()
	defer el.mu.Unlock()
	el.pending++
}

// finish queues the task that delivers the result of a request.
func (el *eventLoop) finish(task func()) {
	el.mu.Lock()
	defer el.mu.Unlock()
	el.pending--
	el.tasks = append(el.tasks, task)
	el.notifyLocked()
}

// post queues a task.
func (el *eventLoop) post(task func()) {
	el.mu.Lock()
	defer el.mu.Unlock()
	el.tasks = append(el.tasks, task)
	el.notifyLocked()
}

// nextTask removes and returns the oldest task, or nil.
func (el *eventLoop) nextTask() func() {
	el.mu.Lock()
	defer el.mu.Unlock()
	if len(el.tasks) == 0 {
		return nil
	}
	task := el.tasks[0]
	el.tasks[0] = nil
	el.tasks = el.tasks[1:]
	return task
}

// idle reports whether nothing can run any more without outside help.
func (el *eventLoop) idle() bool {
	el.mu.Lock()
	defer el.mu.Unlock()
	return el.pending == 0 && len(el.tasks) == 0 && len(el.byID) == 0
}

// waiting reports whether the result of a request is still to come.
func (el *eventLoop) waiting() bool {
	el.mu.Lock()
	defer el.mu.Unlock()
	return el.pending > 0
}

func (el *eventLoop) addTimer(cb goja.Callable, args []goja.Value, delay, interval time.Duration) int {
	el.mu.Lock()
	defer el.mu.Unlock()
	el.nextID++
	entry := &timerEntry{
		id:       el.nextID,
		callback: cb,
		args:     args,
		fireAt:   time.Now().Add(delay),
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

// first returns the earliest live timer, or nil.
func (el *eventLoop) first() *timerEntry {
	el.mu.Lock()
	defer el.mu.Unlock()
	for el.timers.Len() > 0 && el.timers[0].cleared {
		heap.Pop(&el.timers)
	}
	if el.timers.Len() == 0 {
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

func (vm *VM) setupTimers() {
	el := newEventLoop()
	vm.loop = el

	schedule := func(name string, repeat bool) func(goja.FunctionCall) goja.Value {
		return func(call goja.FunctionCall) goja.Value {
			cb, ok := goja.AssertFunction(call.Argument(0))
			if !ok {
				panic(vm.runtime.NewTypeError("%s: callback is not a function", name))
			}
			delay := time.Duration(max(call.Argument(1).ToInteger(), 0)) * time.Millisecond
			interval := time.Duration(0)
			if repeat {
				delay = max(delay, time.Millisecond)
				interval = delay
			}
			var args []goja.Value
			if len(call.Arguments) > 2 {
				args = append(args, call.Arguments[2:]...)
			}
			return vm.runtime.ToValue(el.addTimer(cb, args, delay, interval))
		}
	}
	clearTimer := func(call goja.FunctionCall) goja.Value {
		el.clearTimer(int(call.Argument(0).ToInteger()))
		return goja.Undefined()
	}
	_ = vm.runtime.Set("setTimeout", schedule("setTimeout", false))
	_ = vm.runtime.Set("setInterval", schedule("setInterval", true))
	_ = vm.runtime.Set("clearTimeout", clearTimer)
	_ = vm.runtime.Set("clearInterval", clearTimer)
}
