package p

import (
	"os"
	"sync"
)

func dropBoth(m *sync.Map, path string) {
	swapped := m.CompareAndSwap("k", nil, nil)
	_ = swapped
	err := os.Remove(path)
	_ = err
}
