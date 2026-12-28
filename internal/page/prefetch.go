package page

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
)

// maxScriptFetches is how many scripts of one page are downloaded at a time.
// Browsers use the same number of connections per host.
const maxScriptFetches = 6

// maxPrefetched is after how many bytes no further script of a page load is
// prefetched. Without it a small compressed page could fill the memory. The
// rest is fetched when it is its turn. Downloads that have started by then are
// finished, so up to maxScriptFetches scripts can come on top. It is a variable
// for the tests.
var maxPrefetched int64 = 20 << 20

// errNotPrefetched is the result of a download that was left out.
var errNotPrefetched = errors.New("script not prefetched")

// scriptFetches are the script downloads of one page load.
type scriptFetches struct {
	byURL   map[string]*scriptFetch
	workers sync.WaitGroup
	size    atomic.Int64 // bytes downloaded, which byURL keeps until the end of the load
}

// scriptFetch is the download of one external script. The result may be read
// once done is closed.
type scriptFetch struct {
	url  string
	done chan struct{}
	src  string
	err  error
}

// wait returns the result of the download, or an error once ctx is done.
func (f *scriptFetch) wait(ctx context.Context) (string, error) {
	select {
	case <-f.done:
		return f.src, f.err
	case <-ctx.Done():
		return "", ctx.Err()
	}
}

// prefetchScripts starts downloading the scripts at urls, so that a script
// does not have to wait for the ones before it. Downloads stop when ctx is
// done.
func (p *Page) prefetchScripts(ctx context.Context, urls []string, d *document) *scriptFetches {
	s := &scriptFetches{byURL: make(map[string]*scriptFetch, len(urls))}
	queue := make(chan *scriptFetch, len(urls))
	for _, u := range urls {
		if s.byURL[u] == nil {
			f := &scriptFetch{url: u, done: make(chan struct{})}
			s.byURL[u] = f
			queue <- f
		}
	}
	close(queue)

	for range min(maxScriptFetches, len(s.byURL)) {
		s.workers.Go(func() {
			for f := range queue {
				switch {
				case ctx.Err() != nil:
					f.err = ctx.Err()
				case s.size.Load() >= maxPrefetched:
					f.err = errNotPrefetched
				default:
					f.src, f.err = p.fetchScript(ctx, f.url, d)
					s.size.Add(int64(len(f.src)))
				}
				close(f.done)
			}
		})
	}
	return s
}
