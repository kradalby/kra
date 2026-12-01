package seo

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestRobots(t *testing.T) {
	require.Equal(t, `User-agent: *
Disallow: /admin

Sitemap: https://quiz.example/sitemap.xml
`, Robots(testBase, false, "/admin"))
}

func TestRobotsAllowsAll(t *testing.T) {
	require.Equal(t, `User-agent: *
Allow: /

Sitemap: https://quiz.example/sitemap.xml
`, Robots(testBase, false))
}

func TestRobotsDisallowAll(t *testing.T) {
	require.Equal(t, `User-agent: *
Disallow: /

Sitemap: https://quiz.example/sitemap.xml
`, Robots(testBase, true, "/admin"))
}
