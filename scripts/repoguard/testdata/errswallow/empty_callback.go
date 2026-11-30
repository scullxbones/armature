package p

type closer interface{ Close() error }

func bestEffort(fn func() error, onErr func(error)) {
	if err := fn(); err != nil {
		onErr(err)
	}
}

func use(c closer) {
	bestEffort(c.Close, func(error) {})
}
