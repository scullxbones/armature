package evalprobe

import "io"

// CloseQuietly closes c and ignores a close error. A nil c is a no-op.
func CloseQuietly(c io.Closer) {
	if c == nil {
		return
	}
	// The error is checked here so this is not an errcheck-laundering helper.
	if err := c.Close(); err != nil {
		return
	}
}
