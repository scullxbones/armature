package p

func ignore(err error) {
	var kept error = err
	_ = kept
}
