package p

func ignore(e error) { _ = e }

func use() {
	ignore(os.Remove("x"))
}
