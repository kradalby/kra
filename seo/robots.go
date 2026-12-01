package seo

import "strings"

// Robots is robots.txt: every crawler may read everything but the disallow
// paths. One group for all, because a crawler with a group of its own would
// skip this one and its rules.
//
// disallowAll shuts every crawler out. A crawler that may not fetch a page
// never sees its noindex, so an address linked from elsewhere can still be
// listed: to get pages out of an index, leave them crawlable with
// Meta.NoIndex instead.
func Robots(baseURL string, disallowAll bool, disallow ...string) string {
	var b strings.Builder

	b.WriteString("User-agent: *\n")

	switch {
	case disallowAll:
		b.WriteString("Disallow: /\n")
	// An Allow beside the rules would win over a Disallow of equal length.
	case len(disallow) == 0:
		b.WriteString("Allow: /\n")
	default:
		for _, p := range disallow {
			b.WriteString("Disallow: " + p + "\n")
		}
	}

	b.WriteString("\nSitemap: " + baseURL + "/sitemap.xml\n")

	return b.String()
}
