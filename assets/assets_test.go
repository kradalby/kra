package assets

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/fstest"

	"github.com/stretchr/testify/require"
)

const fontCSS = `@font-face{src:url(/static/fonts/a.woff2)format("woff2")}`

func cfg() Config {
	return Config{
		Prefix:   "/static/",
		Roots:    []string{"dist"},
		Required: []string{"site.css"},
		Missing:  "run go generate ./static",
	}
}

func twoRoots(c *Config) { c.Roots = []string{"files", "dist"} }

func testSet(t *testing.T) *Set {
	t.Helper()

	s, err := New(fstest.MapFS{
		"dist/site.css":      {Data: []byte(fontCSS)},
		"dist/fonts/a.woff2": {Data: []byte("font")},
		"files/favicon.svg":  {Data: []byte("<svg/>")},
		"files/manifest.txt": {Data: []byte("skipped")},
	}, Config{
		Prefix:   "/static/",
		Roots:    []string{"files", "dist"},
		Required: []string{"site.css"},
		Skip:     func(name string) bool { return name == "manifest.txt" },
	})
	require.NoError(t, err)

	return s
}

func TestHandler(t *testing.T) {
	s := testSet(t)
	cssURL := s.URL("site.css")
	hash := s.assets["site.css"].hash

	tests := []struct {
		name        string
		target      string
		header      http.Header
		wantCode    int
		wantType    string
		wantCaching string
	}{
		{name: "hashed", target: cssURL, wantCode: http.StatusOK, wantType: "text/css; charset=utf-8", wantCaching: "public, max-age=31536000, immutable"},
		{name: "stale-hash", target: "/static/site.css?v=000000000000", wantCode: http.StatusOK, wantType: "text/css; charset=utf-8", wantCaching: "no-cache"},
		{name: "no-hash", target: "/static/fonts/a.woff2", wantCode: http.StatusOK, wantType: "font/woff2", wantCaching: "no-cache"},
		{name: "committed-file", target: s.URL("favicon.svg"), wantCode: http.StatusOK, wantType: "image/svg+xml", wantCaching: "public, max-age=31536000, immutable"},
		{name: "revalidate", target: cssURL, header: http.Header{"If-None-Match": {`"` + hash + `"`}}, wantCode: http.StatusNotModified, wantCaching: "public, max-age=31536000, immutable"},
		{name: "unknown", target: "/static/nope.css", wantCode: http.StatusNotFound},
		{name: "skipped", target: "/static/manifest.txt", wantCode: http.StatusNotFound},
		{name: "traversal", target: "/static/../assets.go", wantCode: http.StatusNotFound},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, tt.target, nil)
			for k, v := range tt.header {
				req.Header[k] = v
			}

			rec := httptest.NewRecorder()
			s.Handler().ServeHTTP(rec, req)

			require.Equal(t, tt.wantCode, rec.Code)

			if tt.wantType != "" {
				require.Equal(t, tt.wantType, rec.Header().Get("Content-Type"))
				require.Equal(t, "nosniff", rec.Header().Get("X-Content-Type-Options"))
			}

			if tt.wantCaching != "" {
				require.Equal(t, tt.wantCaching, rec.Header().Get("Cache-Control"))
			}
		})
	}
}

func TestURLPanicsOnUnknownFile(t *testing.T) {
	require.Panics(t, func() { testSet(t).URL("nope.css") })
}

func TestFontURLsAndBytes(t *testing.T) {
	s := testSet(t)
	require.Equal(t, []string{"/static/fonts/a.woff2?v=" + digest([]byte("font"))}, s.FontURLs("site.css"))
	require.Panics(t, func() { s.FontURLs("nope.css") })

	b, ok := s.Bytes("favicon.svg")
	require.True(t, ok)
	require.Equal(t, "<svg/>", string(b))

	b[0] = 'X'
	again, _ := s.Bytes("favicon.svg")
	require.Equal(t, "<svg/>", string(again), "served bytes cannot be changed through Bytes")
}

func TestFontURLsDropRepeats(t *testing.T) {
	s, err := New(fstest.MapFS{
		"dist/site.css": {Data: []byte(`@font-face{src:url(/static/fonts/a.woff2)}` +
			`@font-face{src:url(/static/fonts/b.woff2)}@font-face{src:url(/static/fonts/a.woff2)}`)},
		"dist/fonts/a.woff2": {Data: []byte("a")},
		"dist/fonts/b.woff2": {Data: []byte("b")},
	}, cfg())
	require.NoError(t, err)
	require.Equal(t, []string{
		"/static/fonts/a.woff2?v=" + digest([]byte("a")),
		"/static/fonts/b.woff2?v=" + digest([]byte("b")),
	}, s.FontURLs("site.css"))
}

func TestNew(t *testing.T) {
	t.Run("rewrites-css-urls", func(t *testing.T) {
		s, err := New(fstest.MapFS{
			"dist/site.css":      {Data: []byte(fontCSS)},
			"dist/fonts/a.woff2": {Data: []byte("font")},
		}, cfg())
		require.NoError(t, err)

		got := s.assets["site.css"]
		require.Equal(t,
			`@font-face{src:url(/static/fonts/a.woff2?v=`+digest([]byte("font"))+`)format("woff2")}`,
			string(got.data))
		require.Equal(t, digest(got.data), got.hash)
	})

	t.Run("other-prefix", func(t *testing.T) {
		c := cfg()
		c.Prefix = "/assets/"
		s, err := New(fstest.MapFS{
			"dist/site.css":      {Data: []byte(`a{background:url("/assets/x.png")}`)},
			"dist/x.png":         {Data: []byte("png")},
			"dist/fonts/a.woff2": {Data: []byte("font")},
		}, c)
		require.NoError(t, err)
		require.Contains(t, string(s.assets["site.css"].data), "/assets/x.png?v=")
	})

	t.Run("extra-content-type", func(t *testing.T) {
		c := cfg()
		c.ContentTypes = map[string]string{".txt": "text/plain; charset=utf-8"}
		_, err := New(fstest.MapFS{"dist/site.css": {}, "dist/a.txt": {}}, c)
		require.NoError(t, err)
	})

	failures := []struct {
		name    string
		fsys    fstest.MapFS
		cfg     func(*Config)
		wantErr string
	}{
		{name: "no-css", fsys: fstest.MapFS{"dist/a.png": {}}, wantErr: "go generate ./static"},
		{name: "css-names-missing-file", fsys: fstest.MapFS{"dist/site.css": {Data: []byte(fontCSS)}}, wantErr: "fonts/a.woff2"},
		{name: "shadowed", fsys: fstest.MapFS{"files/site.css": {}, "dist/site.css": {}}, cfg: twoRoots, wantErr: "exists in two of"},
		{name: "unknown-type", fsys: fstest.MapFS{"dist/site.css": {}, "dist/a.gif": {}}, wantErr: `".gif"`},
		{name: "bad-prefix", fsys: fstest.MapFS{"dist/site.css": {}}, cfg: func(c *Config) { c.Prefix = "static" }, wantErr: "Prefix"},
		{name: "missing-root", fsys: fstest.MapFS{"dist/site.css": {}}, cfg: func(c *Config) { c.Roots = []string{"dist", "flies"} }, wantErr: `root "flies"`},
		{name: "css-imports-css", fsys: fstest.MapFS{
			"dist/site.css": {Data: []byte(`@import url("/static/base.css");`)},
			"dist/base.css": {},
		}, wantErr: "other stylesheets"},
	}

	for _, tt := range failures {
		t.Run(tt.name, func(t *testing.T) {
			c := cfg()
			if tt.cfg != nil {
				tt.cfg(&c)
			}

			_, err := New(tt.fsys, c)
			require.ErrorContains(t, err, tt.wantErr)
		})
	}
}
