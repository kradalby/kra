package htmx

import (
	"html"
	"net/http"
	"net/http/httptest"
	"regexp"
	"testing"

	"github.com/chasefleming/elem-go"
	"github.com/chasefleming/elem-go/attrs"
	"github.com/stretchr/testify/require"
)

func TestApplyEmitsOnlySetFields(t *testing.T) {
	require.Equal(t, attrs.Props{}, HX{}.Apply(nil))

	got := HX{
		Get:      "/leaderboard?season=2026&by=wins",
		Target:   "#board",
		Swap:     "outerHTML",
		Encoding: "multipart/form-data",
		PushURL:  "true",
	}.Apply(attrs.Props{attrs.ID: "x"})

	require.Equal(t, attrs.Props{
		attrs.ID:      "x",
		"hx-get":      "/leaderboard?season=2026&by=wins",
		"hx-target":   "#board",
		"hx-swap":     "outerHTML",
		"hx-encoding": "multipart/form-data",
		"hx-push-url": "true",
	}, got)
}

var attrValue = regexp.MustCompile(`hx-(get|confirm)=(?:"([^"]*)"|'([^']*)')`)

// What the browser hands htmx is the rendered value with entities decoded
// once: it must be exactly what the view wrote.
func TestValuesSurviveRenderingExactlyOnce(t *testing.T) {
	const (
		url     = "/leaderboard?season=2026&by=wins"
		confirm = `Replace the results of "Tuesday 24 Nov" & keep the music?`
	)

	out := elem.Button(HX{Get: url, Confirm: confirm}.Apply(nil)).Render()

	require.Equal(t, map[string]string{"get": url, "confirm": confirm}, rendered(out), out)
}

func rendered(out string) map[string]string {
	got := map[string]string{}
	for _, m := range attrValue.FindAllStringSubmatch(out, -1) {
		got[m[1]] = html.UnescapeString(m[2] + m[3])
	}

	return got
}

// elem-go's one quirk, documented on the package: outer single quotes are
// taken as attribute quoting.
func TestOuterSingleQuotesAreLost(t *testing.T) {
	out := elem.Button(HX{Confirm: `'Quizzly Bears'`}.Apply(nil)).Render()
	require.Equal(t, "Quizzly Bears", rendered(out)["confirm"], out)
}

func request(headers map[string]string) *http.Request {
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	for k, v := range headers {
		r.Header.Set(k, v)
	}

	return r
}

func TestIsRequestAndIsPartial(t *testing.T) {
	tests := []struct {
		name             string
		headers          map[string]string
		request, partial bool
	}{
		{"plain browser", nil, false, false},
		{"htmx fragment", map[string]string{"HX-Request": "true", "HX-Request-Type": "partial"}, true, true},
		// Back restores history with a body-targeted request that replaces
		// htmx's default headers: a whole page.
		{"htmx history restore", map[string]string{"HX-Request-Type": "full", "HX-History-Restore-Request": "true"}, true, false},
		{"htmx full page", map[string]string{"HX-Request": "true", "HX-Request-Type": "full"}, true, false},
		{"older htmx", map[string]string{"HX-Request": "true"}, true, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := request(tt.headers)
			require.Equal(t, tt.request, IsRequest(r))
			require.Equal(t, tt.partial, IsPartial(r))
		})
	}
}

func TestRedirect(t *testing.T) {
	rec := httptest.NewRecorder()
	Redirect(rec, request(map[string]string{"HX-Request": "true"}), "/admin/nights/2026-11-24")
	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(t, "/admin/nights/2026-11-24", rec.Header().Get("HX-Redirect"))

	rec = httptest.NewRecorder()
	Redirect(rec, request(map[string]string{"HX-Request-Type": "full", "HX-History-Restore-Request": "true"}), "/admin/")
	require.Equal(t, "/admin/", rec.Header().Get("HX-Redirect"), "history restore is htmx too")

	rec = httptest.NewRecorder()
	Redirect(rec, request(nil), "/admin/")
	require.Equal(t, http.StatusSeeOther, rec.Code)
	require.Equal(t, "/admin/", rec.Header().Get("Location"))
}
