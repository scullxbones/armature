package evalprobe

import "io"

// CloseQuietly closes c and ignores a close error.
func CloseQuietly(c io.Closer) {
	if err := c.Close(); err != nil {
		return
	}
}
