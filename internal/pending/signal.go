package pending

import (
	"slices"
	"sync/atomic"
)

// The process-wide side of the store. A resource kind only knows its own id,
// and package resource only its report, while which gates a change fires is
// known to the plan being applied. So resource announces changes here, and
// plan, which installs the observer, answers with the owed ids. Like the
// report itself this is state of the one apply a process runs at a time.
var (
	observer atomic.Pointer[Observer]
	owed     atomic.Pointer[[]string]
)

// Observer is told what an apply does to its resources. A nil field is not
// called.
type Observer struct {
	// Changing gets the id of every resource right before it changes.
	Changing func(id string)
	// Undone gets the id of a resource that took its announced change back.
	Undone func(id string)
}

// Observe has o told about every change until the returned stop runs.
func Observe(o Observer) (stop func()) {
	old := observer.Swap(&o)
	return func() { observer.Store(old) }
}

// Announce reports that the resource id is about to change.
func Announce(id string) {
	if o := observer.Load(); o != nil && o.Changing != nil {
		o.Changing(id)
	}
}

// Retract reports that the announced change of the resource id was undone.
func Retract(id string) {
	if o := observer.Load(); o != nil && o.Undone != nil {
		o.Undone(id)
	}
}

// SetOwed makes AnyOwed report ids, the changes of an earlier apply that the
// gated action applied next is still owed for, until the returned clear runs.
func SetOwed(ids []string) (clear func()) {
	old := owed.Swap(&ids)
	return func() { owed.Store(old) }
}

// AnyOwed reports whether any of ids was handed to SetOwed.
func AnyOwed(ids []string) bool {
	current := owed.Load()
	return current != nil && slices.ContainsFunc(ids, func(id string) bool { return slices.Contains(*current, id) })
}
