package p

func use() {
	defer func(err error) { _ = err }(os.Remove("x"))
}
