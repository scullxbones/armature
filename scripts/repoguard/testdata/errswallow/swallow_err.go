package p

func swallowErr(err error) { _ = err }

func use() {
	swallowErr(os.Remove("x"))
}
