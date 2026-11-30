package p

import "sync"

func mark(m *sync.Map, k, v any) {
	_ = m.CompareAndSwap(k, nil, v)
}
