package seo

import (
	"encoding/xml"
	"fmt"
	"time"
)

// Page is one indexable address and when its content last changed.
type Page struct {
	// Path is rooted and already URL-escaped, e.g. "/quiz/12".
	Path string
	// Title and Note are for llms.txt (PageItems); the sitemap has no use
	// for them.
	Title, Note string
	// LastMod is zero when unknown, which leaves lastmod out rather than
	// claim a date search engines would learn not to trust.
	LastMod time.Time
}

type urlset struct {
	XMLName xml.Name     `xml:"http://www.sitemaps.org/schemas/sitemap/0.9 urlset"`
	URLs    []sitemapURL `xml:"url"`
}

type sitemapURL struct {
	Loc     string `xml:"loc"`
	LastMod string `xml:"lastmod,omitempty"`
}

// Sitemap is sitemap.xml for pages, in their order. No priority or
// changefreq: Google ignores both.
func Sitemap(baseURL string, pages []Page) ([]byte, error) {
	set := urlset{URLs: make([]sitemapURL, len(pages))}
	for i, p := range pages {
		set.URLs[i] = sitemapURL{Loc: baseURL + p.Path}
		if !p.LastMod.IsZero() {
			set.URLs[i].LastMod = p.LastMod.UTC().Format(time.RFC3339)
		}
	}

	b, err := xml.MarshalIndent(set, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("sitemap: %w", err)
	}

	return append([]byte(xml.Header), append(b, '\n')...), nil
}
