package p

import "io"

func bestEffortClose(c io.Closer) {
	if c == nil {
		return
	}
	_ = c.Close()
}
