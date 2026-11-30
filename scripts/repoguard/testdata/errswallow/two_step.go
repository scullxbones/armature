package p

func dropRemove(p string) {
	err := os.Remove(p)
	_ = err
}
