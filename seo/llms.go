package seo

import (
	"cmp"
	"net/url"
	"strings"
)

// Site is what /llms.txt says about a site.
type Site struct {
	Name string
	// Summary is the one paragraph an assistant quotes; keep it factual.
	Summary string
	// Facts are plain lines under the summary: address, phone, opening days.
	Facts []string
	// Body is free Markdown after the facts: anything an assistant should
	// know that is not a list. No headings; those are Sections.
	Body     string
	Sections []Section
}

// Section is one heading in /llms.txt with its list.
type Section struct {
	Title string
	// Intro is prose under the heading; also the place to say a list is
	// empty, so the heading does not stand alone.
	Intro string
	Items []Item
}

// Item is one list line: a link when it has a Path, plain text otherwise.
type Item struct {
	Text string
	// Path is site-relative, rooted and already URL-escaped, or absolute.
	Path string
	// Note follows a link after a colon: what the page is for.
	Note string
}

// PageItems lists the sitemap's pages for a Section, so llms.txt names every
// indexable page from the same list as sitemap.xml. A page without a Title
// is listed by its path.
func PageItems(pages []Page) []Item {
	items := make([]Item, len(pages))
	for i, p := range pages {
		items[i] = Item{Text: cmp.Or(p.Title, p.Path), Path: p.Path, Note: p.Note}
	}

	return items
}

// LLMs is /llms.txt (llmstxt.org): the site in a few lines of Markdown for AI
// assistants. Serve it as text/plain; charset=utf-8. Text is written as
// given, so it may hold Markdown and must not hold a line break.
func LLMs(baseURL string, s Site) string {
	var b strings.Builder

	b.WriteString("# " + s.Name + "\n")

	if s.Summary != "" {
		b.WriteString("\n> " + s.Summary + "\n")
	}

	if len(s.Facts) > 0 {
		b.WriteString("\n")

		for _, f := range s.Facts {
			b.WriteString("- " + f + "\n")
		}
	}

	if s.Body != "" {
		b.WriteString("\n" + strings.TrimSpace(s.Body) + "\n")
	}

	for _, sec := range s.Sections {
		b.WriteString("\n## " + sec.Title + "\n\n")

		if sec.Intro != "" {
			b.WriteString(sec.Intro + "\n")

			if len(sec.Items) > 0 {
				b.WriteString("\n")
			}
		}

		for _, it := range sec.Items {
			b.WriteString("- " + it.line(baseURL) + "\n")
		}
	}

	return b.String()
}

func (it Item) line(baseURL string) string {
	if it.Path == "" {
		return it.Text
	}

	href := it.Path
	if u, err := url.Parse(href); err != nil || !u.IsAbs() {
		href = baseURL + href
	}

	l := "[" + it.Text + "](" + href + ")"
	if it.Note != "" {
		l += ": " + it.Note
	}

	return l
}
