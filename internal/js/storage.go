package js

import (
	"errors"
	"slices"
	"sync"
)

// maxStorageSize limits the keys and values one origin may store, in bytes.
const maxStorageSize = 5 * 1024 * 1024

var errStorageFull = errors.New("the storage quota has been exceeded")

// Storage holds what pages keep in localStorage or sessionStorage, separately
// for each origin. It lives in memory only. Pages may share one Storage, also
// from different goroutines.
type Storage struct {
	mu    sync.Mutex
	areas map[string]*storageArea
}

// NewStorage returns an empty Storage.
func NewStorage() *Storage { return &Storage{areas: make(map[string]*storageArea)} }

// area returns the items of an origin.
func (s *Storage) area(origin string) *storageArea {
	s.mu.Lock()
	defer s.mu.Unlock()
	a := s.areas[origin]
	if a == nil {
		a = &storageArea{items: make(map[string]string)}
		s.areas[origin] = a
	}
	return a
}

type storageArea struct {
	mu    sync.Mutex
	items map[string]string
	order []string // keys, oldest first
	size  int
}

func (a *storageArea) get(key string) (string, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	v, ok := a.items[key]
	return v, ok
}

func (a *storageArea) set(key, value string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	old, exists := a.items[key]
	size := a.size + len(value) - len(old)
	if !exists {
		size += len(key)
	}
	if size > maxStorageSize {
		return errStorageFull
	}
	if !exists {
		a.order = append(a.order, key)
	}
	a.items[key], a.size = value, size
	return nil
}

func (a *storageArea) remove(key string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if old, ok := a.items[key]; ok {
		a.size -= len(key) + len(old)
		delete(a.items, key)
		a.order = slices.DeleteFunc(a.order, func(k string) bool { return k == key })
	}
}

func (a *storageArea) clear() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.items, a.order, a.size = make(map[string]string), nil, 0
}

func (a *storageArea) keys() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return slices.Clone(a.order)
}
