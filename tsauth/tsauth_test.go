package tsauth

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"tailscale.com/client/tailscale/apitype"
	"tailscale.com/ipn/ipnstate"
	"tailscale.com/tailcfg"
	"tailscale.com/tailcfg/peercap"
)

const capName peercap.Cap = "kradalby.no/cap/test"

const (
	adminHost = "quiz.tail1234.ts.net"

	kristine = "100.64.0.1:40000"
	anders   = "100.64.0.2:40000"
	monitor  = "100.64.0.3:40000"
	stranger = "100.64.0.9:40000"
)

// fakeTailnet answers as tsnet would. A nil entry in who is the local API's
// JSON null; statusErr and noSelf are a node that cannot say who it is.
type fakeTailnet struct {
	who       map[string]*apitype.WhoIsResponse
	statusErr error
	noSelf    bool
}

func (f *fakeTailnet) WhoIs(_ context.Context, addr string) (*apitype.WhoIsResponse, error) {
	w, ok := f.who[addr]
	if !ok {
		return nil, errors.New("no peer with that address")
	}

	return w, nil
}

func (f *fakeTailnet) StatusWithoutPeers(context.Context) (*ipnstate.Status, error) {
	if f.statusErr != nil {
		return nil, f.statusErr
	}

	if f.noSelf {
		return &ipnstate.Status{}, nil
	}

	return &ipnstate.Status{
		Self:         &ipnstate.PeerStatus{DNSName: adminHost + "."},
		TailscaleIPs: []netip.Addr{netip.MustParseAddr("100.64.0.100"), netip.MustParseAddr("fd7a:115c:a1e0::100")},
	}, nil
}

func peer(login, display string, caps ...string) *apitype.WhoIsResponse {
	w := &apitype.WhoIsResponse{
		Node:        &tailcfg.Node{ComputedName: strings.Split(login, "@")[0] + "-laptop"},
		UserProfile: &tailcfg.UserProfile{LoginName: login, DisplayName: display},
		CapMap:      tailcfg.PeerCapMap{},
	}
	for _, c := range caps {
		w.CapMap[capName] = append(w.CapMap[capName], tailcfg.RawMessage(c))
	}

	return w
}

func newFakeTailnet() *fakeTailnet {
	return &fakeTailnet{who: map[string]*apitype.WhoIsResponse{
		kristine: peer("kristine@example.com", "Kristine", `{"admin":true}`),
		anders:   peer("anders@example.com", "Anders"),
		monitor:  peer("tagged-devices", ""),
	}}
}

// echo answers with the caller's name, so a test sees who got in.
var echo = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
	u, _ := UserFrom(r.Context())
	_, _ = w.Write([]byte(u.Name))
})

type denied struct{ got []Denial }

func (d *denied) deny(w http.ResponseWriter, _ *http.Request, den Denial) {
	d.got = append(d.got, den)
	http.Error(w, den.Code, http.StatusForbidden)
}

func newHandler(t *testing.T, cfg Config) (http.Handler, *denied) {
	t.Helper()

	d := &denied{}
	if cfg.Cap == "" {
		cfg.Cap = capName
	}
	cfg.Deny = d.deny

	h, err := Require(cfg, echo)
	require.NoError(t, err)

	return h, d
}

// do sends a request as it arrives on a listener at local.
func do(h http.Handler, method, from, host string, headers map[string]string) *httptest.ResponseRecorder {
	return doOn(h, "100.64.0.100:443", method, from, host, headers)
}

func doOn(h http.Handler, local, method, from, host string, headers map[string]string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, "/admin/", nil)
	r = r.WithContext(context.WithValue(r.Context(), http.LocalAddrContextKey,
		net.TCPAddrFromAddrPort(netip.MustParseAddrPort(local))))
	r.RemoteAddr = from
	r.Host = cmp.Or(host, adminHost)
	for k, v := range headers {
		r.Header.Set(k, v)
	}

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, r)

	return rec
}

func TestRequireConfig(t *testing.T) {
	_, err := Require(Config{Tailnet: newFakeTailnet()}, echo)
	require.ErrorIs(t, err, errNoCap)

	_, err = Require(Config{Cap: capName}, echo)
	require.ErrorIs(t, err, errNoTailnet)

	// What web.TailscaleLocalClient returns when tsnet cannot start.
	var client *fakeTailnet
	_, err = Require(Config{Cap: capName, Tailnet: client}, echo)
	require.ErrorIs(t, err, errNoTailnet)

	_, err = Require(Config{Cap: capName, Dev: true}, echo)
	require.NoError(t, err, "dev needs no tailnet")
}

func TestRefusalsAreLogged(t *testing.T) {
	var buf bytes.Buffer

	h, err := Require(Config{Cap: capName, Tailnet: newFakeTailnet(), Log: slog.New(slog.NewTextHandler(&buf, nil))}, echo)
	require.NoError(t, err)

	rec := do(h, http.MethodGet, anders, "", nil)
	require.Equal(t, http.StatusForbidden, rec.Code, "default refusal is a plain 403")
	require.Contains(t, buf.String(), "code=forbidden")
	require.Contains(t, buf.String(), "user=anders@example.com")
	require.Contains(t, buf.String(), "path=/admin/")
}

func TestAccess(t *testing.T) {
	callers := []struct {
		name    string
		from    string
		host    string
		allowed bool
		code    string
	}{
		{"admin user", kristine, "", true, ""},
		{"admin user by short name", kristine, "quiz", true, ""},
		{"admin user by address", kristine, "100.64.0.100:80", true, ""},
		{"admin user by IPv6 address", kristine, "[fd7a:115c:a1e0::100]", true, ""},
		{"admin user by IPv6 address and port", kristine, "[fd7a:115c:a1e0::100]:80", true, ""},
		{"admin user, trailing dot and caps", kristine, "QUIZ.tail1234.ts.net.", true, ""},
		{"tailnet user without the grant", anders, "", false, CodeForbidden},
		{"monitoring node", monitor, "", false, CodeForbidden},
		{"no identity", stranger, "", false, CodeForbidden},
		// A page elsewhere whose DNS name was rebound to this node's address.
		{"admin user, foreign host", kristine, "quiz.evil.example", false, CodeWrongHost},
		{"admin user, foreign address", kristine, "100.64.0.5", false, CodeWrongHost},
	}

	for _, c := range callers {
		for _, method := range []string{http.MethodGet, http.MethodPost} {
			t.Run(c.name+" "+method, func(t *testing.T) {
				h, d := newHandler(t, Config{Tailnet: newFakeTailnet()})
				rec := do(h, method, c.from, c.host, nil)

				if c.allowed {
					require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
					require.Equal(t, "Kristine", rec.Body.String())

					return
				}

				require.Equal(t, http.StatusForbidden, rec.Code)
				require.NotContains(t, rec.Body.String(), "Kristine")
				require.Len(t, d.got, 1)
				require.Equal(t, c.code, d.got[0].Code)
			})
		}
	}
}

// Whatever the tailnet cannot tell, the answer is no, never a crash.
func TestAccessWhenTheTailnetCannotTell(t *testing.T) {
	tests := []struct {
		name    string
		breakIt func(*Config, *fakeTailnet)
	}{
		{"status fails", func(_ *Config, tn *fakeTailnet) { tn.statusErr = errors.New("tailscaled is not running") }},
		{"no self", func(_ *Config, tn *fakeTailnet) { tn.noSelf = true }},
		{"WhoIs answers null", func(_ *Config, tn *fakeTailnet) { tn.who[kristine] = nil }},
		{"no user profile", func(_ *Config, tn *fakeTailnet) { tn.who[kristine].UserProfile = nil }},
		{"unknown peer", func(_ *Config, tn *fakeTailnet) { delete(tn.who, kristine) }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tn := newFakeTailnet()
			cfg := Config{Tailnet: tn}
			tt.breakIt(&cfg, tn)

			h, d := newHandler(t, cfg)
			rec := do(h, http.MethodGet, kristine, "", nil)
			require.Equal(t, http.StatusForbidden, rec.Code)
			require.Equal(t, CodeForbidden, d.got[0].Code)
		})
	}
}

func TestHasAdminCap(t *testing.T) {
	tests := []struct {
		name string
		caps []string
		want bool
	}{
		{"admin", []string{`{"admin":true}`}, true},
		{"one of several", []string{`{"admin":false}`, `{"admin":true}`}, true},
		{"false", []string{`{"admin":false}`}, false},
		{"empty", []string{`{}`}, false},
		{"malformed", []string{`"admin"`}, false},
		{"malformed beside a good one", []string{`{"admin":"yes"}`, `{"admin":true}`}, true},
		{"metrics is not admin", []string{`{"metrics":true}`}, false},
		{"none", nil, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.want, HasAdminCap(peer("x@example.com", "X", tt.caps...).CapMap, capName))
		})
	}

	require.False(t, HasAdminCap(peer("x@example.com", "X", `{"admin":true}`).CapMap, "kradalby.no/cap/other"),
		"a grant for another app is not this one")
}

func TestAllowPicksTheGrant(t *testing.T) {
	tn := newFakeTailnet()
	tn.who[monitor] = peer("tagged-devices", "", `{"metrics":true}`)

	h, _ := newHandler(t, Config{Tailnet: tn, Allow: func(c Cap) bool { return c.Admin || c.Metrics }})

	for from, want := range map[string]int{
		monitor:  http.StatusOK,
		kristine: http.StatusOK,
		anders:   http.StatusForbidden,
	} {
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.RemoteAddr = from
		req.Host = adminHost
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)

		require.Equal(t, want, rec.Code, from)
	}
}

func TestDisplayNameFallsBackToLogin(t *testing.T) {
	tn := newFakeTailnet()
	tn.who[kristine].UserProfile.DisplayName = ""

	h, _ := newHandler(t, Config{Tailnet: tn})
	require.Equal(t, "kristine@example.com", do(h, http.MethodGet, kristine, "", nil).Body.String())
}

// Dev has no tailnet: every caller is DevUser, as long as the browser came
// by a loopback name.
func TestDev(t *testing.T) {
	h, d := newHandler(t, Config{Dev: true, DevUser: User{Name: "Developer"}})

	for _, host := range []string{"127.0.0.1:8090", "localhost:8090", "[::1]:8090"} {
		rec := doOn(h, "127.0.0.1:8090", http.MethodGet, "127.0.0.1:5000", host, nil)
		require.Equal(t, http.StatusOK, rec.Code, host)
		require.Equal(t, "Developer", rec.Body.String(), host)
	}

	rec := doOn(h, "[::1]:8090", http.MethodGet, "[::1]:5000", "localhost:8090", nil)
	require.Equal(t, http.StatusOK, rec.Code, "IPv6 loopback listener")

	rec = doOn(h, "127.0.0.1:8090", http.MethodGet, "127.0.0.1:5000", "rebound.example:8090", nil)
	require.Equal(t, http.StatusForbidden, rec.Code)
	require.Equal(t, CodeWrongHost, d.got[0].Code)

	// Dev on 0.0.0.0: anyone who reaches the port can claim Host: localhost.
	rec = doOn(h, "192.168.1.10:8090", http.MethodGet, "192.168.1.20:5000", "localhost:8090", nil)
	require.Equal(t, http.StatusForbidden, rec.Code)
	require.Equal(t, CodeForbidden, d.got[1].Code)

	// No listener address at all is not loopback either.
	r := httptest.NewRequest(http.MethodGet, "/admin/", nil)
	r.Host = "localhost"
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, r)
	require.Equal(t, http.StatusForbidden, rec.Code)
}

func TestCheckDevListen(t *testing.T) {
	for addr, ok := range map[string]bool{
		"127.0.0.1:8090": true,
		"localhost:8090": true,
		"[::1]:8090":     true,
		"0.0.0.0:8090":   false,
		":8090":          false,
		"[::]:8090":      false,
		"10.0.0.1:8090":  false,
		"127.0.0.1":      false,
	} {
		err := CheckDevListen(addr)
		if ok {
			require.NoError(t, err, addr)
		} else {
			require.ErrorIs(t, err, ErrDevNotLoopback, addr)
		}
	}
}

// The admin is cookie-less, but a page elsewhere can still make a browser on
// the tailnet send a request: writes must come from the admin's own origin.
func TestCrossOriginWrites(t *testing.T) {
	tests := []struct {
		name    string
		method  string
		headers map[string]string
		want    int
	}{
		{"same origin", http.MethodPost, map[string]string{"Sec-Fetch-Site": "same-origin", "Origin": "https://" + adminHost}, http.StatusOK},
		{"no browser headers (curl)", http.MethodPost, nil, http.StatusOK},
		{"cross site", http.MethodPost, map[string]string{"Sec-Fetch-Site": "cross-site"}, http.StatusForbidden},
		{"same site, other host", http.MethodPost, map[string]string{"Sec-Fetch-Site": "same-site"}, http.StatusForbidden},
		{"foreign origin, old browser", http.MethodPost, map[string]string{"Origin": "https://evil.example"}, http.StatusForbidden},
		{"cross site delete", http.MethodDelete, map[string]string{"Sec-Fetch-Site": "cross-site"}, http.StatusForbidden},
		// Reads stay possible: another site cannot see the answer anyway.
		{"cross site read", http.MethodGet, map[string]string{"Sec-Fetch-Site": "cross-site"}, http.StatusOK},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h, d := newHandler(t, Config{Tailnet: newFakeTailnet()})
			rec := do(h, tt.method, kristine, "", tt.headers)
			require.Equal(t, tt.want, rec.Code, rec.Body.String())

			if tt.want == http.StatusForbidden {
				require.Equal(t, CodeCrossOrigin, d.got[0].Code)
				require.Equal(t, "Kristine", d.got[0].User.Name, "the refused caller is known for the log")
			}
		})
	}
}

func TestRefusalLogIsBounded(t *testing.T) {
	var buf bytes.Buffer

	h, err := Require(Config{Cap: capName, Tailnet: newFakeTailnet(), Log: slog.New(slog.NewTextHandler(&buf, nil))}, echo)
	require.NoError(t, err)

	long := strings.Repeat("a", 10_000)
	r := httptest.NewRequest(http.MethodGet, "/admin/"+long, nil)
	r.RemoteAddr = kristine
	r.Host = long + ".example"
	h.ServeHTTP(httptest.NewRecorder(), r)

	require.Contains(t, buf.String(), "wrong_host")
	require.Less(t, buf.Len(), 1000, "a caller cannot make the log line large")
}
