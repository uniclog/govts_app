package node

import (
	"container/list"
	"time"
)

// lru is a table with a size limit. When it is full, the entry that has not
// been used for the longest time goes. Losing one is harmless: whatever is
// kept here can be found again. The caller does the locking.
type lru[K comparable, V any] struct {
	limit int
	order *list.List // of *lruEntry, the last used first
	items map[K]*list.Element
}

type lruEntry[K comparable, V any] struct {
	key   K
	value V
	until time.Time
}

func newLRU[K comparable, V any](limit int) *lru[K, V] {
	return &lru[K, V]{limit: limit, order: list.New(), items: map[K]*list.Element{}}
}

func (t *lru[K, V]) get(key K, now time.Time) (V, bool) {
	var none V
	element := t.items[key]
	if element == nil {
		return none, false
	}
	entry := element.Value.(*lruEntry[K, V])
	if !now.Before(entry.until) {
		t.delete(key)
		return none, false
	}
	t.order.MoveToFront(element)
	return entry.value, true
}

func (t *lru[K, V]) put(key K, value V, until time.Time) {
	if element := t.items[key]; element != nil {
		entry := element.Value.(*lruEntry[K, V])
		entry.value, entry.until = value, until
		t.order.MoveToFront(element)
		return
	}
	if t.order.Len() >= t.limit {
		t.delete(t.order.Back().Value.(*lruEntry[K, V]).key)
	}
	t.items[key] = t.order.PushFront(&lruEntry[K, V]{key: key, value: value, until: until})
}

// each goes from the last used entry until f returns false.
func (t *lru[K, V]) each(now time.Time, f func(K, V) bool) {
	for element := t.order.Front(); element != nil; element = element.Next() {
		if entry := element.Value.(*lruEntry[K, V]); now.Before(entry.until) && !f(entry.key, entry.value) {
			return
		}
	}
}

func (t *lru[K, V]) delete(key K) {
	if element := t.items[key]; element != nil {
		t.order.Remove(element)
		delete(t.items, key)
	}
}

// deleteIf removes the expired entries and those that match.
func (t *lru[K, V]) deleteIf(now time.Time, match func(V) bool) {
	for key, element := range t.items {
		entry := element.Value.(*lruEntry[K, V])
		if !now.Before(entry.until) || (match != nil && match(entry.value)) {
			t.delete(key)
		}
	}
}

func (t *lru[K, V]) len() int { return t.order.Len() }
