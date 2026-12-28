package network

import (
	"fmt"
	"io"

	uzerr "github.com/nyasuto/uzura/internal/errors"
)

const (
	// MaxDocumentSize is the largest page body that is accepted, counted after
	// decompression and conversion to UTF-8. The DOM takes several times the
	// size of its source, and a small compressed response can expand without
	// bound.
	MaxDocumentSize = 20 * 1024 * 1024

	// maxRobotsSize is how much of a robots.txt is read. RFC 9309 requires
	// crawlers to handle at least 500 KiB.
	maxRobotsSize = 500 * 1024

	// maxDrainSize is how much of a discarded body is read so that its
	// connection can be reused. A longer body costs more than a new connection.
	maxDrainSize = 64 * 1024
)

// limitBody returns a reader that fails with ErrBodyTooLarge once r has
// produced more than limit bytes. Unlike io.LimitReader it does not end
// quietly, which would make a cut-off page look complete.
func limitBody(r io.Reader, limit int64) io.Reader {
	return &limitedBody{r: r, limit: limit, left: limit}
}

type limitedBody struct {
	r     io.Reader
	limit int64
	left  int64
}

func (l *limitedBody) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	// Ask for one byte past the limit to tell a body that ends exactly there
	// from one that goes on.
	if int64(len(p)) > l.left+1 {
		p = p[:l.left+1]
	}
	n, err := l.r.Read(p)
	if int64(n) > l.left {
		n = int(l.left)
		l.left = 0
		return n, fmt.Errorf("%w: limit is %d bytes", uzerr.ErrBodyTooLarge, l.limit)
	}
	l.left -= int64(n)
	return n, err
}
