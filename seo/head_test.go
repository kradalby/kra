package seo

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/kradalby/kra/golden"
)

const testBase = "https://quiz.example"

func render(t *testing.T, m Meta) string {
	t.Helper()

	nodes, err := Tags(testBase, m)
	require.NoError(t, err)

	var b strings.Builder
	for _, n := range nodes {
		b.WriteString(n.Render())
	}

	return b.String()
}

func TestTags(t *testing.T) {
	golden.HTML(t, "tags", render(t, Meta{
		Title: "Next quiz", SiteName: "Leiden Pub Quiz", Description: "Every Tuesday.",
		Path: "/next", Locale: "en_GB",
		Image:  Image{URL: "/static/share.jpg", Type: "image/jpeg", Width: 1200, Height: 630, Alt: "A full pub"},
		JSONLD: []any{map[string]string{"@type": "WebSite", "name": "</script><b>"}},
	}))
}

// A page with only a title still says what it must, and nothing empty.
func TestTagsMinimal(t *testing.T) {
	got := render(t, Meta{Title: "Not found"})

	require.Contains(t, got, "<title>Not found</title>")
	require.Contains(t, got, `<meta content="summary" name="twitter:card">`)
	require.NotContains(t, got, "canonical")
	require.NotContains(t, got, "og:url")
	require.NotContains(t, got, "og:image")
	require.NotContains(t, got, `content=""`)
}

func TestTagsKeepAnAbsoluteImage(t *testing.T) {
	got := render(t, Meta{Title: "A", Image: Image{URL: "https://cdn.example/a.jpg"}})

	require.Contains(t, got, `<meta content="https://cdn.example/a.jpg" property="og:image">`)
}

func TestTagsNoIndex(t *testing.T) {
	got := render(t, Meta{Title: "Beta", NoIndex: true})

	require.Contains(t, got, `<meta content="noindex" name="robots">`)
	require.NotContains(t, got, "max-image-preview")
}

func TestFullTitle(t *testing.T) {
	require.Equal(t, "A | Site", Meta{Title: "A", SiteName: "Site"}.FullTitle())
	require.Equal(t, "Site", Meta{SiteName: "Site"}.FullTitle())
	require.Equal(t, "A", Meta{Title: "A"}.FullTitle())
}

func TestJSONLDWithoutNodes(t *testing.T) {
	n, err := JSONLD()
	require.NoError(t, err)
	require.Contains(t, n.Render(), `"@graph":[]`)
}

func TestJSONLDRefusesWhatCannotMarshal(t *testing.T) {
	_, err := JSONLD(func() {})
	require.Error(t, err)

	_, err = Tags(testBase, Meta{JSONLD: []any{func() {}}})
	require.Error(t, err)
}
