package page

import (
	"context"
	"sync"
)

// maxScriptFetches is how many scripts of one page are downloaded at a time.
// Browsers use the same number of connections per host.
const maxScriptFetches = 6

// scriptFetches are the script downloads of one page load.
type scriptFetches struct {
	byURL   map[string]*scriptFetch
	workers sync.WaitGroup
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
func (p *Page) prefetchScripts(ctx context.Context, urls []string, pageURL string) *scriptFetches {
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
				if f.err = ctx.Err(); f.err == nil {
					f.src, f.err = p.fetchScript(ctx, f.url, pageURL)
				}
				close(f.done)
			}
		})
	}
	return s
}
