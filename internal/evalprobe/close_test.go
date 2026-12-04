package evalprobe

import (
	"errors"
	"testing"
)

type errCloser struct {
	err error
}

func (c errCloser) Close() error { return c.err }

func TestCloseQuietlyIgnoresCloseError(t *testing.T) {
	t.Parallel()
	CloseQuietly(errCloser{err: errors.New("close failed")})
}
