package events

import "sync"

// Broker fans out lightweight, payload-free wakeup signals per task.
// Notifications NEVER carry event data; subscribers always read committed
// rows from the database in cursor order.
type Broker struct {
	mu   sync.RWMutex
	subs map[string]map[chan struct{}]struct{}
}

// NewBroker creates a new wakeup broker.
func NewBroker() *Broker {
	return &Broker{
		subs: make(map[string]map[chan struct{}]struct{}),
	}
}

// Subscribe registers a buffered wakeup channel for taskID and returns it along
// with an idempotent unsubscribe function.
func (b *Broker) Subscribe(taskID string) (<-chan struct{}, func()) {
	ch := make(chan struct{}, 1)
	b.mu.Lock()
	if b.subs[taskID] == nil {
		b.subs[taskID] = make(map[chan struct{}]struct{})
	}
	b.subs[taskID][ch] = struct{}{}
	b.mu.Unlock()

	var once sync.Once
	unsub := func() {
		once.Do(func() {
			b.mu.Lock()
			if set, ok := b.subs[taskID]; ok {
				delete(set, ch)
				if len(set) == 0 {
					delete(b.subs, taskID)
				}
			}
			b.mu.Unlock()
		})
	}
	return ch, unsub
}

// Notify wakes all subscribers currently listening on taskID. Callers MUST only
// call Notify after the writing transaction has committed.
func (b *Broker) Notify(taskID string) {
	b.mu.RLock()
	set := b.subs[taskID]
	for ch := range set {
		select {
		case ch <- struct{}{}:
		default:
			// A wakeup is already queued; coalescing is safe because readers
			// always replay from the database.
		}
	}
	b.mu.RUnlock()
}
