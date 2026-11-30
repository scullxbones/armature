package p

import "os"

func dropRemove(p string) {
	err := os.Remove(p)
	_ = err
}
