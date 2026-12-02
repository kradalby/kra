// Package seo is what a public page tells search engines and link previews:
// the head tags, robots.txt and sitemap.xml, and llms.txt for AI assistants.
// Site policy (which pages, which schema.org nodes) stays with the caller.
package seo

import (
	"cmp"
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"

	"github.com/chasefleming/elem-go"
	"github.com/chasefleming/elem-go/attrs"
)

// Meta is what a page says about itself.
type Meta struct {
	// Title is the page's own title; <title> adds SiteName after it.
	Title    string
	SiteName string
	// Description is the search result snippet and the preview text.
	Description string
	// Path is the canonical path, rooted and already URL-escaped, e.g.
	// "/about". Empty for a page with no address of its own (404), which
	// then gets no canonical link.
	Path string
	// Locale is og:locale, e.g. "nb_NO"; empty leaves it out.
	Locale string
	// Image is the link preview; the zero Image leaves it out.
	Image Image
	// JSONLD are the page's schema.org nodes: any values that marshal to
	// JSON objects with an "@type".
	JSONLD []any
	// NoIndex keeps the page out of search engines.
	NoIndex bool
}

// Image is a share image.
type Image struct {
	// URL is site-relative, which Tags makes absolute, or already absolute
	// (a CDN).
	URL string
	// Type is the MIME type; scrapers read JPEG and PNG most reliably.
	Type          string
	Width, Height int
	Alt           string
}

// FullTitle is the page's <title>.
func (m Meta) FullTitle() string {
	switch {
	case m.Title == "":
		return m.SiteName
	case m.SiteName == "":
		return m.Title
	default:
		return m.Title + " | " + m.SiteName
	}
}

// Tags are the page's <head> tags about itself. baseURL is the site's
// origin without a trailing slash.
func Tags(baseURL string, m Meta) ([]elem.Node, error) {
	tags := []elem.Node{elem.Title(nil, elem.Text(m.FullTitle()))}

	if m.Description != "" {
		tags = append(tags, named("description", m.Description))
	}

	// Google shows large previews only when a page allows them.
	robots := "max-image-preview:large"
	if m.NoIndex {
		robots = "noindex"
	}

	tags = append(tags, named("robots", robots))

	if m.Path != "" {
		tags = append(tags, elem.Link(attrs.Props{attrs.Rel: "canonical", attrs.Href: baseURL + m.Path}))
	}

	tags = append(tags, property("og:type", "website"))
	og := func(p, v string) {
		if v != "" {
			tags = append(tags, property(p, v))
		}
	}
	og("og:site_name", m.SiteName)
	og("og:locale", m.Locale)
	// The site name has its own tag, so previews do not show it twice.
	og("og:title", cmp.Or(m.Title, m.SiteName))
	og("og:description", m.Description)

	if m.Path != "" {
		og("og:url", baseURL+m.Path)
	}

	card := "summary"

	if img := m.Image; img.URL != "" {
		card = "summary_large_image"

		src := img.URL
		if u, err := url.Parse(src); err != nil || !u.IsAbs() {
			src = baseURL + src
		}

		og("og:image", src)
		og("og:image:type", img.Type)

		if img.Width > 0 && img.Height > 0 {
			og("og:image:width", strconv.Itoa(img.Width))
			og("og:image:height", strconv.Itoa(img.Height))
		}

		og("og:image:alt", img.Alt)
	}

	tags = append(tags, named("twitter:card", card))

	if len(m.JSONLD) > 0 {
		ld, err := JSONLD(m.JSONLD...)
		if err != nil {
			return nil, err
		}

		tags = append(tags, ld)
	}

	return tags, nil
}

type graph struct {
	Context string `json:"@context"`
	Graph   []any  `json:"@graph"`
}

// JSONLD is nodes as one schema.org JSON-LD block. json.Marshal escapes <, >
// and &, so no text in the data can end the element; the raw node keeps the
// HTML renderer from escaping the JSON a second time.
func JSONLD(nodes ...any) (elem.Node, error) {
	// No nodes must be an empty graph, not null.
	b, err := json.Marshal(graph{Context: "https://schema.org", Graph: append([]any{}, nodes...)})
	if err != nil {
		return nil, fmt.Errorf("seo: JSON-LD: %w", err)
	}

	return elem.Script(attrs.Props{attrs.Type: "application/ld+json"}, elem.Raw(string(b))), nil
}

func named(name, content string) elem.Node {
	return elem.Meta(attrs.Props{attrs.Name: name, attrs.Content: content})
}

func property(p, content string) elem.Node {
	return elem.Meta(attrs.Props{"property": p, attrs.Content: content})
}
