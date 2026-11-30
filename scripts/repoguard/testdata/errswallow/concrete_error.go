package p

type pathErr struct{}

func (pathErr) Error() string { return "x" }

func makeErr() pathErr { return pathErr{} }

func ignore() { _ = makeErr() }
