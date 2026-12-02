package seo

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestLLMs(t *testing.T) {
	require.Equal(t, `# Leiden Pub Quiz

> A pub quiz in Leiden, every Tuesday.

- Where: Cafe Example, Leiden
- Language: English

Bring a pen. The quiz master's word is final.

Winners pick next week's theme.

## Pages

- [Next quiz](https://quiz.example/next): date, theme and how to join
- [Photos](https://cdn.example/photos)

## Coming quizzes

No quiz is planned right now.

## Rules

Teams of up to six.

- No phones
`, LLMs(testBase, Site{
		Name:    "Leiden Pub Quiz",
		Summary: "A pub quiz in Leiden, every Tuesday.",
		Facts:   []string{"Where: Cafe Example, Leiden", "Language: English"},
		Body:    "Bring a pen. The quiz master's word is final.\n\nWinners pick next week's theme.\n",
		Sections: []Section{
			{Title: "Pages", Items: []Item{
				{Text: "Next quiz", Path: "/next", Note: "date, theme and how to join"},
				{Text: "Photos", Path: "https://cdn.example/photos"},
			}},
			{Title: "Coming quizzes", Intro: "No quiz is planned right now."},
			{Title: "Rules", Intro: "Teams of up to six.", Items: []Item{{Text: "No phones"}}},
		},
	}))
}

// One list of pages feeds both sitemap.xml and llms.txt.
func TestPageItemsCoverTheSitemap(t *testing.T) {
	pages := []Page{
		{Path: "/", Title: "Home", Note: "the next quiz"},
		{Path: "/archive"},
	}

	_, err := Sitemap(testBase, pages)
	require.NoError(t, err)

	require.Equal(t, `# Site

## Pages

- [Home](https://quiz.example/): the next quiz
- [/archive](https://quiz.example/archive)
`, LLMs(testBase, Site{Name: "Site", Sections: []Section{{Title: "Pages", Items: PageItems(pages)}}}))
}

func TestLLMsNameOnly(t *testing.T) {
	require.Equal(t, "# Site\n", LLMs(testBase, Site{Name: "Site"}))
}
