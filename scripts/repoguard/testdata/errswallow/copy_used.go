package p

func logCopy(err error) {
	kept := err
	if kept != nil {
		println(kept)
	}
}
