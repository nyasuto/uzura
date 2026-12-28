package page

import (
	"context"

	"github.com/nyasuto/uzura/internal/dom"
)

// sendResourceHints requests favicon.ico and pre-extracted sub-resource URLs
// (CSS/JS) of d. Resource URLs must be extracted before calling this method to
// avoid racing with JS DOM mutations. ctx is that of the page, not of the
// navigation: hints go on after the load but end when the page is closed. The
// request interceptor does not see them, because no response is used.
func (p *Page) sendResourceHints(ctx context.Context, d *document, resourceURLs []string) {
	// The page chose these URLs, whether or not its scripts run.
	fetcher := p.pageFetcher(d.private)
	fetcher.FetchFavicon(ctx, d.url)
	fetcher.FetchResourceHints(ctx, d.url, resourceURLs)
}

// extractResourceURLs collects CSS and JS URLs from <link rel="stylesheet"> and
// <script src="..."> elements in the document. Scripts are left out when the
// page load fetches them anyway in order to run them.
func extractResourceURLs(doc *dom.Document, withScripts bool) []string {
	var urls []string
	collectResourceURLs(doc, withScripts, &urls)
	return urls
}

func collectResourceURLs(n dom.Node, withScripts bool, urls *[]string) {
	if elem, ok := n.(*dom.Element); ok {
		switch elem.LocalName() {
		case "link":
			rel := elem.GetAttribute("rel")
			href := elem.GetAttribute("href")
			if rel == "stylesheet" && href != "" {
				*urls = append(*urls, href)
			}
		case "script":
			src := elem.GetAttribute("src")
			if withScripts && src != "" {
				*urls = append(*urls, src)
			}
		}
	}
	for _, child := range n.ChildNodes() {
		collectResourceURLs(child, withScripts, urls)
	}
}
