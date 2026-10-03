// Package hooks is the document lifecycle event bus.
package hooks

import (
	"context"
	"sync"

	"github.com/jackc/pgx/v5"

	"lms/internal/actor"
	"lms/internal/document"
)

// Event is a lifecycle event.
type Event string

const (
	BeforeInsert Event = "before_insert"
	Validate     Event = "validate"
	BeforeSave   Event = "before_save"
	AfterInsert  Event = "after_insert"
	OnUpdate     Event = "on_update"
	OnTrash      Event = "on_trash"
	AfterDelete  Event = "after_delete"
	// AfterCommit runs after the transaction commits (best effort, errors logged).
	AfterCommit Event = "after_commit"
)

// Ctx is passed to hook functions.
type Ctx struct {
	Ctx   context.Context
	Tx    pgx.Tx
	Actor actor.Actor
	Doc   document.Doc
	Old   document.Doc // nil on insert
	IsNew bool
	// Flags lets callers pass hints (e.g. "ignore_permissions").
	Flags map[string]bool
}

// Fn is a hook.
type Fn func(*Ctx) error

// Bus dispatches events.
type Bus struct {
	mu sync.RWMutex
	h  map[string]map[Event][]Fn
}

// New returns an empty bus.
func New() *Bus { return &Bus{h: map[string]map[Event][]Fn{}} }

// On registers fn for doctype ("*" for all) and event.
func (b *Bus) On(doctype string, ev Event, fn Fn) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.h[doctype] == nil {
		b.h[doctype] = map[Event][]Fn{}
	}
	b.h[doctype][ev] = append(b.h[doctype][ev], fn)
}

// Fire runs specific handlers then wildcard handlers; first error aborts.
func (b *Bus) Fire(ev Event, doctype string, hc *Ctx) error {
	b.mu.RLock()
	fns := append(append([]Fn{}, b.h[doctype][ev]...), b.h["*"][ev]...)
	b.mu.RUnlock()
	for _, fn := range fns {
		if err := fn(hc); err != nil {
			return err
		}
	}
	return nil
}
