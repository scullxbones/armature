package p

func ignore(err error) {
	var kept = err
	_ = kept
}
