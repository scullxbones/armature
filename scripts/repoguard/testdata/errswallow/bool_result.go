package p

import "sync"

func mark(m *sync.Map, k, v any) {
	_ = m.CompareAndSwap(k, nil, v)
}

func markLater(m *sync.Map, k, v any) {
	swapped := m.CompareAndSwap(k, nil, v)
	_ = swapped
}
