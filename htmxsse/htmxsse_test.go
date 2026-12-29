package htmxsse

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

// Deferred scripts run in page order and before htmx starts; async ones do not.
func TestScriptIsDeferred(t *testing.T) {
	require.Contains(t, Script().Render(), "defer")
	require.NotContains(t, Script().Render(), "async")
}
