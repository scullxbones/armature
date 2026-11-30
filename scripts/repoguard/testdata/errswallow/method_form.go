package p

type sink struct{}

func (sink) swallowErr(err error) { _ = err }

func use(s sink) { s.swallowErr(os.Remove("x")) }
