package htmxjs

import (
	"net/http"
	"net/http/httptest"
	"regexp"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestScriptIsServed(t *testing.T) {
	src := regexp.MustCompile(`src="([^"]+)"`).FindStringSubmatch(Script().Render())
	require.Len(t, src, 2, Script().Render())
	require.Contains(t, src[1], Prefix+name+"?v=")

	mux := http.NewServeMux()
	mux.Handle("GET "+Prefix, Handler())

	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, src[1], nil))

	require.Equal(t, http.StatusOK, rec.Code)
	require.Contains(t, rec.Header().Get("Content-Type"), "javascript")
	require.Contains(t, rec.Header().Get("Cache-Control"), "immutable")
	require.Greater(t, rec.Body.Len(), 1000)
}

// Fails when an update of the file drops the change the package doc describes.
func TestStartsAfterDeferredScripts(t *testing.T) {
	js, ok := set().Bytes(name)
	require.True(t, ok)
	require.Contains(t, string(js),
		`"complete"!==document.readyState?document.addEventListener("DOMContentLoaded",`)
	require.Contains(t, Script().Render(), "defer")
}
