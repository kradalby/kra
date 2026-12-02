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

func TestLLMsNameOnly(t *testing.T) {
	require.Equal(t, "# Site\n", LLMs(testBase, Site{Name: "Site"}))
}
