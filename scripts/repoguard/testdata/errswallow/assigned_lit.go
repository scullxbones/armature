package p

import "io"

var swallowClose = func(c io.Closer) { _ = c.Close() }
