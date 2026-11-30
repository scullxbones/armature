package p

import "io"

func swallowClose(c io.Closer) { _ = c.Close() }

func use(c io.Closer) { swallowClose(c) }
