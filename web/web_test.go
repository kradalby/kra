package web

import (
	"context"
	"errors"
	"io"
	"log"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"tailscale.com/client/tailscale/apitype"
	"tailscale.com/ipn/ipnstate"
	"tailscale.com/tailcfg"
)

func TestFirstLabel(t *testing.T) {
	tests := []struct {
		input string
		want  string
	}{
		{"foo.bar.baz", "foo"},
		{"single", "single"},
		{"", ""},
		{"dot.", "dot"},
		{".leading", ""},
	}

	for _, tt := range tests {
		t.Run(tt.input, func(t *testing.T) {
			got := firstLabel(tt.input)
			if got != tt.want {
				t.Errorf("firstLabel(%q) = %q, want %q", tt.input, got, tt.want)
			}
		})
	}
}

func mustNewServer(t *testing.T, cfg ServerConfig, opts ...Option) *KraWeb {
	t.Helper()

	k, err := NewServer(cfg, opts...)
	if err != nil {
		t.Fatalf("NewServer() error = %v", err)
	}

	return k
}

func TestNewServerDefaults(t *testing.T) {
	k := mustNewServer(t, ServerConfig{Hostname: "testhost", AuthKeyPath: "/tmp/key", LocalAddr: "localhost:0"})

	if k.hostname != "testhost" {
		t.Errorf("hostname = %q, want %q", k.hostname, "testhost")
	}
	if k.tsKeyPath != "/tmp/key" {
		t.Errorf("tsKeyPath = %q, want %q", k.tsKeyPath, "/tmp/key")
	}
	if k.localAddr != "localhost:0" {
		t.Errorf("localAddr = %q, want %q", k.localAddr, "localhost:0")
	}
	if k.verbose {
		t.Error("verbose should be false by default")
	}
	if k.enableTS {
		t.Error("enableTS should be false by default")
	}
	if k.controlURL != "" {
		t.Errorf("controlURL = %q, want empty string", k.controlURL)
	}
	if k.mux == nil {
		t.Error("mux should not be nil")
	}
	if k.tsmux == nil {
		t.Error("tsmux should not be nil")
	}
}

func TestWithOptions(t *testing.T) {
	customLogger := slog.Default()
	customStdLogger := log.Default()

	k := mustNewServer(t,
		ServerConfig{Hostname: "host", LocalAddr: "localhost:0"},
		WithControlURL("https://control.example.com"),
		WithVerbose(true),
		WithLogger(customLogger),
		WithStdLogger(customStdLogger),
		WithTailscale(true),
		WithTailscaleStateDir("/tmp/state"),
		WithAuthKey("tskey-auth-test"),
	)

	if k.controlURL != "https://control.example.com" {
		t.Errorf("controlURL = %q, want %q", k.controlURL, "https://control.example.com")
	}
	if !k.verbose {
		t.Error("verbose should be true")
	}
	if k.logger != customLogger {
		t.Error("logger not set correctly")
	}
	if k.stdLogger != customStdLogger {
		t.Error("stdLogger not set correctly")
	}
	if !k.enableTS {
		t.Error("enableTS should be true")
	}
	if k.tsStateDir != "/tmp/state" {
		t.Errorf("tsStateDir = %q, want %q", k.tsStateDir, "/tmp/state")
	}
	if k.authKey != "tskey-auth-test" {
		t.Errorf("authKey = %q, want %q", k.authKey, "tskey-auth-test")
	}
}

func TestHandleRegistersOnBothMuxes(t *testing.T) {
	k := mustNewServer(t, ServerConfig{Hostname: "host", LocalAddr: "localhost:0"})

	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})

	k.Handle("/test", handler)

	// Test that the route is registered on the local mux
	req := httptest.NewRequest(http.MethodGet, "/test", nil)
	rec := httptest.NewRecorder()
	k.mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Errorf("local mux: got status %d, want %d", rec.Code, http.StatusOK)
	}

	// Test that the route is registered on the TS mux
	rec = httptest.NewRecorder()
	k.tsmux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Errorf("ts mux: got status %d, want %d", rec.Code, http.StatusOK)
	}
}

func TestHandleTSOnlyRegistersOnlyOnTSMux(t *testing.T) {
	k := mustNewServer(t, ServerConfig{Hostname: "host", LocalAddr: "localhost:0"})

	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ts-only"))
	})

	k.HandleTSOnly("/ts-secret", handler)

	// Test that the route IS on the TS mux
	req := httptest.NewRequest(http.MethodGet, "/ts-secret", nil)
	rec := httptest.NewRecorder()
	k.tsmux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Errorf("ts mux: got status %d, want %d", rec.Code, http.StatusOK)
	}

	// Test that the route is NOT on the local mux (will 404 or redirect to /)
	rec = httptest.NewRecorder()
	k.mux.ServeHTTP(rec, req)
	if rec.Body.String() == "ts-only" {
		t.Error("local mux should not have the ts-only handler")
	}
}

func TestNewServerValidation(t *testing.T) {
	tests := []struct {
		name    string
		cfg     ServerConfig
		wantErr bool
	}{
		{
			name: "valid config without tailscale",
			cfg: ServerConfig{
				Hostname:        "test",
				LocalAddr:       "localhost:0",
				EnableTailscale: false,
			},
			wantErr: false,
		},
		{
			name: "missing local addr",
			cfg: ServerConfig{
				Hostname:        "test",
				LocalAddr:       "",
				EnableTailscale: false,
			},
			wantErr: true,
		},
		{
			name: "tailscale enabled without hostname",
			cfg: ServerConfig{
				Hostname:        "",
				LocalAddr:       "localhost:0",
				EnableTailscale: true,
			},
			wantErr: true,
		},
		{
			name: "valid config with tailscale",
			cfg: ServerConfig{
				Hostname:        "myhost",
				LocalAddr:       "localhost:0",
				EnableTailscale: true,
				AuthKey:         "tskey-auth-test",
			},
			wantErr: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			kw, err := NewServer(tt.cfg)
			if (err != nil) != tt.wantErr {
				t.Errorf("NewServer() error = %v, wantErr %v", err, tt.wantErr)
				return
			}
			if !tt.wantErr && kw == nil {
				t.Error("NewServer() returned nil KraWeb for valid config")
			}
		})
	}
}

func TestDebugHandlerWithTS(t *testing.T) {
	k := mustNewServer(t, ServerConfig{Hostname: "host", LocalAddr: "localhost:0", EnableTailscale: true})
	dh := k.DebugHandler()
	if dh == nil {
		t.Error("DebugHandler() should not return nil when TS is enabled")
	}
}

func TestDebugHandlerWithoutTS(t *testing.T) {
	k := mustNewServer(t, ServerConfig{Hostname: "host", LocalAddr: "localhost:0"})
	dh := k.DebugHandler()
	if dh != nil {
		t.Error("DebugHandler() should return nil when TS is disabled")
	}
}

func TestNewServerConfiguresTailscale(t *testing.T) {
	keyPath := filepath.Join(t.TempDir(), "key")
	if err := os.WriteFile(keyPath, []byte("  tskey-auth-file\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name    string
		cfg     ServerConfig
		opts    []Option
		wantKey string
		wantErr bool
	}{
		{
			name:    "key from config",
			cfg:     ServerConfig{AuthKey: " tskey-auth-cfg "},
			wantKey: "tskey-auth-cfg",
		},
		{
			name:    "key from file",
			cfg:     ServerConfig{AuthKeyPath: keyPath},
			wantKey: "tskey-auth-file",
		},
		{
			name:    "key beats file",
			cfg:     ServerConfig{AuthKey: "tskey-auth-cfg", AuthKeyPath: keyPath},
			wantKey: "tskey-auth-cfg",
		},
		{
			name:    "option beats config",
			cfg:     ServerConfig{AuthKey: "tskey-auth-cfg"},
			opts:    []Option{WithAuthKey("tskey-auth-opt")},
			wantKey: "tskey-auth-opt",
		},
		{
			name:    "missing key file",
			cfg:     ServerConfig{AuthKeyPath: filepath.Join(t.TempDir(), "nope")},
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.cfg.Hostname = "host"
			tt.cfg.LocalAddr = "localhost:0"
			tt.cfg.EnableTailscale = true

			k, err := NewServer(tt.cfg, tt.opts...)
			if tt.wantErr {
				if err == nil {
					t.Fatal("NewServer() error = nil, want error")
				}

				return
			}
			if err != nil {
				t.Fatalf("NewServer() error = %v", err)
			}

			// tsnet reads its config once, on first Start or LocalClient,
			// so it must be complete before NewServer returns.
			if k.tsSrv.AuthKey != tt.wantKey {
				t.Errorf("tsSrv.AuthKey = %q, want %q", k.tsSrv.AuthKey, tt.wantKey)
			}
			if k.tsSrv.Logf == nil {
				t.Error("tsSrv.Logf is nil")
			}

			for _, path := range []string{"/metrics", "/who", "/quitquitquit"} {
				req := httptest.NewRequest(http.MethodGet, path, nil)
				if _, pattern := k.tsmux.Handler(req); pattern != path {
					t.Errorf("tsmux pattern for %s = %q, want %q", path, pattern, path)
				}
			}
		})
	}
}

// Mirrors hvor, which grabs the LocalClient (starting tsnet) before serving.
func TestListenAndServeAfterLocalClient(t *testing.T) {
	k, err := NewServer(
		ServerConfig{
			Hostname:        "kra-test",
			LocalAddr:       "127.0.0.1:0",
			AuthKey:         "tskey-auth-test",
			EnableTailscale: true,
		},
		WithVerbose(true),
		WithTailscaleStateDir(t.TempDir()),
		WithControlURL("http://127.0.0.1:1"),
	)
	if err != nil {
		t.Fatalf("NewServer() error = %v", err)
	}
	// Runs before TempDir removal, in case ListenAndServe fails before it closes tsnet.
	t.Cleanup(func() { _ = k.tsSrv.Close() })

	if k.TailscaleLocalClient() == nil {
		t.Fatal("TailscaleLocalClient() = nil")
	}

	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()

	if err := k.ListenAndServe(ctx); err != nil {
		t.Fatalf("ListenAndServe() error = %v", err)
	}
}

func TestHandleLocalRegistersOnlyOnLocalMux(t *testing.T) {
	k := mustNewServer(t, ServerConfig{Hostname: "host", LocalAddr: "localhost:0"})

	k.HandleLocal("/public", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("public"))
	}))

	req := httptest.NewRequest(http.MethodGet, "/public", nil)

	rec := httptest.NewRecorder()
	k.mux.ServeHTTP(rec, req)
	if rec.Body.String() != "public" {
		t.Errorf("local mux: got %q, want %q", rec.Body.String(), "public")
	}

	rec = httptest.NewRecorder()
	k.tsmux.ServeHTTP(rec, req)
	if rec.Body.String() == "public" {
		t.Error("ts mux must not serve a local-only handler")
	}
}

func TestWithoutOpsHandlers(t *testing.T) {
	k := mustNewServer(t, ServerConfig{Hostname: "host", LocalAddr: "localhost:0", EnableTailscale: true},
		WithoutOpsHandlers())

	for _, path := range []string{"/who", "/quitquitquit"} {
		req := httptest.NewRequest(http.MethodPost, path, nil)
		if _, pattern := k.tsmux.Handler(req); pattern == path {
			t.Errorf("tsmux still serves %s", path)
		}
	}

	req := httptest.NewRequest(http.MethodGet, "/metrics", nil)
	if _, pattern := k.tsmux.Handler(req); pattern != "/metrics" {
		t.Errorf("tsmux pattern for /metrics = %q, want /metrics", pattern)
	}
}

type fakeStatus struct {
	st  *ipnstate.Status
	err error
}

func (f fakeStatus) StatusWithoutPeers(context.Context) (*ipnstate.Status, error) { return f.st, f.err }

func TestOwnHostOnly(t *testing.T) {
	self := &ipnstate.Status{
		Self:         &ipnstate.PeerStatus{DNSName: "quiz.tail1234.ts.net."},
		TailscaleIPs: []netip.Addr{netip.MustParseAddr("100.64.0.100")},
	}
	ok := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusOK) })

	tests := []struct {
		name string
		src  fakeStatus
		host string
		want int
	}{
		{"fqdn", fakeStatus{st: self}, "quiz.tail1234.ts.net", http.StatusOK},
		{"short name, as Prometheus scrapes", fakeStatus{st: self}, "quiz:80", http.StatusOK},
		{"address", fakeStatus{st: self}, "100.64.0.100", http.StatusOK},
		{"rebound name", fakeStatus{st: self}, "quiz.evil.example", http.StatusMisdirectedRequest},
		{"status fails", fakeStatus{err: errors.New("down")}, "quiz", http.StatusServiceUnavailable},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/metrics", nil)
			req.Host = tt.host
			rec := httptest.NewRecorder()
			ownHostOnly(tt.src, slog.Default(), ok).ServeHTTP(rec, req)

			if rec.Code != tt.want {
				t.Errorf("status = %d, want %d", rec.Code, tt.want)
			}
		})
	}
}

// The option must reach what the tailnet listener serves, not only exist.
func TestTailnetHostCheckWiring(t *testing.T) {
	self := fakeStatus{st: &ipnstate.Status{
		Self:         &ipnstate.PeerStatus{DNSName: "quiz.tail1234.ts.net."},
		TailscaleIPs: []netip.Addr{netip.MustParseAddr("100.64.0.100")},
	}}

	for _, tt := range []struct {
		name string
		opts []Option
		want int
	}{
		{"off by default", nil, http.StatusOK},
		{"on", []Option{WithTailnetHostCheck()}, http.StatusMisdirectedRequest},
	} {
		t.Run(tt.name, func(t *testing.T) {
			k := mustNewServer(t, ServerConfig{Hostname: "quiz", LocalAddr: "localhost:0", EnableTailscale: true}, tt.opts...)
			k.HandleTSOnly("/admin/", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))

			req := httptest.NewRequest(http.MethodGet, "/admin/", nil)
			req.Host = "quiz.evil.example"
			rec := httptest.NewRecorder()
			k.tsHandler(self).ServeHTTP(rec, req)

			if rec.Code != tt.want {
				t.Errorf("status = %d, want %d", rec.Code, tt.want)
			}
		})
	}
}

type fakeTailnet struct {
	fakeStatus

	who map[string]*apitype.WhoIsResponse
}

func (f fakeTailnet) WhoIs(_ context.Context, addr string) (*apitype.WhoIsResponse, error) {
	w, ok := f.who[addr]
	if !ok {
		return nil, errors.New("no peer with that address")
	}

	return w, nil
}

func opsPeer(caps ...string) *apitype.WhoIsResponse {
	w := &apitype.WhoIsResponse{
		Node:        &tailcfg.Node{ComputedName: "peer"},
		UserProfile: &tailcfg.UserProfile{LoginName: "peer@example.com"},
		CapMap:      tailcfg.PeerCapMap{},
	}
	for _, c := range caps {
		w.CapMap[OpsCap] = append(w.CapMap[OpsCap], tailcfg.RawMessage(c))
	}

	return w
}

func TestOpsNeedTheOpsCap(t *testing.T) {
	const (
		admin    = "100.64.0.1:40000"
		scraper  = "100.64.0.2:40000"
		stranger = "100.64.0.3:40000"
	)

	k := mustNewServer(t, ServerConfig{Hostname: "quiz", LocalAddr: "localhost:0", EnableTailscale: true})
	// As the homekit bridges do: more specific than /debug/, so it outranks it.
	own := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {})
	k.Handle("/debug/hap", own)
	k.HandleFunc("GET /debug/eventbus", own)
	k.HandleTSOnly("GET /metrics", own)
	// A host pattern is tried before every host-less one.
	k.Handle("quiz/{x}/pin", own)
	k.Handle("/public", own)
	k.tailnet = fakeTailnet{
		st: &ipnstate.Status{
			Self:         &ipnstate.PeerStatus{DNSName: "quiz.tail1234.ts.net."},
			TailscaleIPs: []netip.Addr{netip.MustParseAddr("100.64.0.100")},
		},
		who: map[string]*apitype.WhoIsResponse{
			admin:    opsPeer(`{"admin":true}`),
			scraper:  opsPeer(`{"metrics":true}`),
			stranger: opsPeer(),
		},
	}

	tests := []struct {
		name, from, method, path, host string
		want                           int
	}{
		{"admin reads metrics", admin, http.MethodGet, "/metrics", "quiz", http.StatusOK},
		{"admin opens debug", admin, http.MethodGet, "/debug/", "quiz", http.StatusOK},
		{"admin opens statsviz", admin, http.MethodGet, "/debug/statsviz/", "quiz", http.StatusOK},
		// GET, so the handler answers without stopping the test process.
		{"admin reaches quit", admin, http.MethodGet, "/quitquitquit", "quiz", http.StatusMethodNotAllowed},
		{"scraper reads metrics by short name", scraper, http.MethodGet, "/metrics", "quiz:80", http.StatusOK},
		{"scraper gets no debug", scraper, http.MethodGet, "/debug/", "quiz", http.StatusForbidden},
		{"scraper gets no pprof", scraper, http.MethodGet, "/debug/pprof/", "quiz", http.StatusForbidden},
		{"scraper cannot quit", scraper, http.MethodPost, "/quitquitquit", "quiz", http.StatusForbidden},
		{"scraper is not told who", scraper, http.MethodGet, "/who", "quiz", http.StatusForbidden},
		{"stranger gets no metrics", stranger, http.MethodGet, "/metrics", "quiz", http.StatusForbidden},
		{"stranger cannot quit", stranger, http.MethodPost, "/quitquitquit", "quiz", http.StatusForbidden},
		{"stranger gets no statsviz", stranger, http.MethodGet, "/debug/statsviz/", "quiz", http.StatusForbidden},
		{"admin reaches a caller's debug page", admin, http.MethodGet, "/debug/hap", "quiz", http.StatusOK},
		{"stranger gets no caller's debug page", stranger, http.MethodGet, "/debug/hap", "quiz", http.StatusForbidden},
		{"scraper gets no caller's debug page", scraper, http.MethodGet, "/debug/eventbus", "quiz", http.StatusForbidden},
		{"stranger gets no method-qualified metrics", stranger, http.MethodGet, "/metrics", "quiz", http.StatusForbidden},
		{"stranger gets nothing through a host pattern", stranger, http.MethodGet, "/debug/pin", "quiz", http.StatusForbidden},
		{"stranger gets nothing by a doubled slash", stranger, http.MethodGet, "//debug/hap", "quiz", http.StatusForbidden},
		{"stranger reads a public page", stranger, http.MethodGet, "/public", "quiz", http.StatusOK},
		{"admin through a rebound name", admin, http.MethodGet, "/metrics", "quiz.evil.example", http.StatusForbidden},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(tt.method, tt.path, nil)
			req.RemoteAddr = tt.from
			req.Host = tt.host
			rec := httptest.NewRecorder()
			k.tsHandler(nil).ServeHTTP(rec, req)

			if rec.Code != tt.want {
				t.Errorf("status = %d, want %d", rec.Code, tt.want)
			}
		})
	}
}

func noindex(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Robots-Tag", "noindex")
		next.ServeHTTP(w, r)
	})
}

// The mux answers these itself, before any handler a service registers.
var muxAnswers = []struct {
	method, path string
	want         int
}{
	{http.MethodGet, "/lokaler//", http.StatusTemporaryRedirect},
	{http.MethodGet, "/unknown", http.StatusNotFound},
	{http.MethodPost, "/lokaler/", http.StatusMethodNotAllowed},
}

// startServe serves k on a port of its own. stop ends it, done carries what it
// returned.
func startServe(t testing.TB, k *KraWeb) (url string, stop context.CancelFunc, done <-chan error) {
	t.Helper()

	l, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)

	ctx, cancel := context.WithCancel(t.Context())

	ch, ended := make(chan error, 1), make(chan struct{})
	go func() {
		defer close(ended)
		ch <- k.serve(ctx, func() (net.Listener, error) { return l, nil })
	}()

	// Joined, so a failing test does not remove the state directory under tsnet.
	t.Cleanup(func() { cancel(); <-ended })

	return "http://" + l.Addr().String(), cancel, ch
}

// tailnetOnLoopback puts the tailnet ports of k on loopback, because the tailnet
// needs a control server. It returns the URL of each port.
func tailnetOnLoopback(t testing.TB, k *KraWeb, ports ...string) map[string]string {
	t.Helper()

	urls, lns := map[string]string{}, map[string]net.Listener{}
	for _, port := range ports {
		l, err := net.Listen("tcp", "127.0.0.1:0")
		require.NoError(t, err)
		t.Cleanup(func() { _ = l.Close() })

		lns[port], urls[port] = l, "http://"+l.Addr().String()
	}

	k.tsListen = func(_, addr string) (net.Listener, error) {
		if l, ok := lns[addr]; ok {
			return l, nil
		}

		return nil, errors.New("not on loopback: " + addr)
	}

	return urls
}

// recv fails the test instead of hanging it.
func recv[T any](t testing.TB, ch <-chan T, what string) T {
	t.Helper()

	select {
	case v := <-ch:
		return v
	case <-time.After(2 * drainTimeout):
		require.FailNow(t, "timed out waiting for "+what)
		panic("unreachable")
	}
}

var testClient = &http.Client{
	Timeout:       2 * drainTimeout,
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

type result struct {
	body string
	err  error
}

func do(method, url string, body io.Reader) <-chan result {
	ch := make(chan result, 1)

	go func() {
		req, err := http.NewRequest(method, url, body)
		if err != nil {
			ch <- result{err: err}
			return
		}

		resp, err := testClient.Do(req)
		if err != nil {
			ch <- result{err: err}
			return
		}

		b, err := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		ch <- result{string(b), err}
	}()

	return ch
}

func TestLocalMiddlewareWrapsMuxAnswers(t *testing.T) {
	k := mustNewServer(t, ServerConfig{LocalAddr: "127.0.0.1:0"}, WithLocalMiddleware(noindex))
	k.HandleLocal("GET /lokaler/", http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))

	url, stop, done := startServe(t, k)

	for _, tt := range muxAnswers {
		req, err := http.NewRequest(tt.method, url+tt.path, nil)
		require.NoError(t, err)

		resp, err := testClient.Do(req)
		require.NoError(t, err)
		require.NoError(t, resp.Body.Close())

		require.Equal(t, tt.want, resp.StatusCode, tt.path)
		require.Equal(t, "noindex", resp.Header.Get("X-Robots-Tag"), tt.path)
	}

	stop()
	require.NoError(t, recv(t, done, "serve to return"))
}

func TestTailnetMiddlewareWrapsMuxAnswers(t *testing.T) {
	k := mustNewServer(t, ServerConfig{Hostname: "quiz", LocalAddr: "localhost:0", EnableTailscale: true},
		WithTailnetMiddleware(noindex))
	k.HandleTSOnly("GET /lokaler/", http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))

	for _, tt := range muxAnswers {
		rec := httptest.NewRecorder()
		k.tsHandler(fakeStatus{}).ServeHTTP(rec, httptest.NewRequest(tt.method, tt.path, nil))

		require.Equal(t, tt.want, rec.Code, tt.path)
		require.Equal(t, "noindex", rec.Result().Header.Get("X-Robots-Tag"), tt.path)
	}
}

func TestTailnetMiddlewareWrapsRefusals(t *testing.T) {
	const stranger = "100.64.0.3:40000"

	self := &ipnstate.Status{
		Self:         &ipnstate.PeerStatus{DNSName: "quiz.tail1234.ts.net."},
		TailscaleIPs: []netip.Addr{netip.MustParseAddr("100.64.0.100")},
	}
	k := mustNewServer(t, ServerConfig{Hostname: "quiz", LocalAddr: "localhost:0", EnableTailscale: true},
		WithTailnetMiddleware(noindex), WithTailnetHostCheck())
	k.tailnet = fakeTailnet{
		fakeStatus: fakeStatus{st: self},
		who:        map[string]*apitype.WhoIsResponse{stranger: opsPeer()},
	}

	for _, tt := range []struct {
		name, host, path string
		want             int
	}{
		{"host check", "quiz.evil.example", "/", http.StatusMisdirectedRequest},
		{"ops gate", "quiz", "/debug/", http.StatusForbidden},
	} {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, tt.path, nil)
			req.RemoteAddr = stranger
			req.Host = tt.host
			rec := httptest.NewRecorder()
			k.tsHandler(fakeStatus{st: self}).ServeHTTP(rec, req)

			require.Equal(t, tt.want, rec.Code)
			require.Equal(t, "noindex", rec.Result().Header.Get("X-Robots-Tag"))
		})
	}
}

// A nil handler makes net/http serve http.DefaultServeMux, pprof included.
func TestNilMiddlewareResultRefused(t *testing.T) {
	none := func(http.Handler) http.Handler { return nil }

	for name, opt := range map[string]Option{
		"local":   WithLocalMiddleware(none),
		"tailnet": WithTailnetMiddleware(none),
	} {
		t.Run(name, func(t *testing.T) {
			k := mustNewServer(t, ServerConfig{Hostname: "kra-test", LocalAddr: "127.0.0.1:0", AuthKey: "tskey-auth-test", EnableTailscale: true},
				opt, WithTailscaleStateDir(t.TempDir()), WithControlURL("http://127.0.0.1:1"))

			ctx, cancel := context.WithTimeout(t.Context(), drainTimeout)
			defer cancel()

			require.ErrorIs(t, k.ListenAndServe(ctx), errNilHandler)
		})
	}
}

// The caller may have started the node through TailscaleLocalClient, so a failed
// start must close it too.
func TestFailedStartClosesNode(t *testing.T) {
	taken, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	t.Cleanup(func() { _ = taken.Close() })

	for _, tt := range []struct {
		name, addr string
		opts       []Option
	}{
		{"port taken", taken.Addr().String(), nil},
		{"nil handler", "127.0.0.1:0", []Option{WithLocalMiddleware(func(http.Handler) http.Handler { return nil })}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			k := mustNewServer(t, ServerConfig{Hostname: "kra-test", LocalAddr: tt.addr, AuthKey: "tskey-auth-test", EnableTailscale: true},
				append(tt.opts, WithTailscaleStateDir(t.TempDir()), WithControlURL("http://127.0.0.1:1"))...)
			require.NotNil(t, k.TailscaleLocalClient())

			ctx, cancel := context.WithTimeout(t.Context(), drainTimeout)
			defer cancel()

			require.Error(t, k.ListenAndServe(ctx))
			require.ErrorIs(t, k.tsSrv.Close(), net.ErrClosed)
		})
	}
}

// served is a KraWeb with h on every kind of listener.
func served(t *testing.T, h http.HandlerFunc) (k *KraWeb, urls map[string]string, stop context.CancelFunc, done <-chan error) {
	t.Helper()

	k = mustNewServer(t, ServerConfig{Hostname: "kra-test", LocalAddr: "127.0.0.1:0", AuthKey: "tskey-auth-test", EnableTailscale: true},
		WithTailscaleStateDir(t.TempDir()), WithControlURL("http://127.0.0.1:1"),
		WithTailnetListener(TailnetListener{Addr: ":8443", Handler: h, Plain: true}))
	k.Handle("/", h)

	ports := tailnetOnLoopback(t, k, ":443", ":80", ":8443")
	local, stop, done := startServe(t, k)

	return k, map[string]string{"local": local, "tailnet pages": ports[":80"], "tailnet listener": ports[":8443"]}, stop, done
}

var listeners = []string{"local", "tailnet pages", "tailnet listener"}

// A request in flight at shutdown must finish before serve returns, or the
// process exits under it. It may need the node until then.
func TestServeDrainsBeforeReturn(t *testing.T) {
	for _, listener := range listeners {
		t.Run(listener, func(t *testing.T) {
			started, release := make(chan struct{}), make(chan struct{})
			letGo := sync.OnceFunc(func() { close(release) })

			var k *KraWeb

			k, urls, stop, done := served(t, func(w http.ResponseWriter, r *http.Request) {
				close(started)
				<-release

				if _, err := k.tailnet.StatusWithoutPeers(r.Context()); err != nil {
					_, _ = w.Write([]byte(err.Error()))
					return
				}

				_, _ = w.Write([]byte("done"))
			})
			t.Cleanup(letGo)

			url := urls[listener]
			got := do(http.MethodGet, url, nil)
			recv(t, started, "the handler to start")

			stop()

			// Refused connections mean the shutdown is under way.
			require.Eventually(t, func() bool {
				conn, err := net.Dial("tcp", strings.TrimPrefix(url, "http://"))
				if err == nil {
					_ = conn.Close()
				}

				return err != nil
			}, time.Second, 5*time.Millisecond)

			select {
			case err := <-done:
				t.Fatalf("serve returned (%v) with a request in flight", err)
			case <-time.After(200 * time.Millisecond):
			}

			letGo()

			require.Equal(t, result{body: "done"}, recv(t, got, "the slow answer"))
			require.NoError(t, recv(t, done, "serve to return"))
		})
	}
}

// A request that outlives the drain loses its connection and its context.
func TestServeCutsAfterDrain(t *testing.T) {
	for _, listener := range listeners {
		for _, tt := range []struct {
			name, method, body string
		}{
			{"get", http.MethodGet, ""},
			// net/http does not notice a closed connection while a body is unread.
			{"unread body", http.MethodPost, "unread"},
		} {
			t.Run(listener+" "+tt.name, func(t *testing.T) {
				t.Parallel()

				started, ended := make(chan struct{}), make(chan struct{})
				_, urls, stop, done := served(t, func(_ http.ResponseWriter, r *http.Request) {
					close(started)
					<-r.Context().Done()
					close(ended)
				})

				got := do(tt.method, urls[listener], strings.NewReader(tt.body))
				recv(t, started, "the handler to start")

				begin := time.Now()
				stop()
				require.NoError(t, recv(t, done, "serve to return"))
				require.GreaterOrEqual(t, time.Since(begin), drainTimeout)

				recv(t, ended, "the request context to end")
				require.Error(t, recv(t, got, "the cut answer").err)
			})
		}
	}
}

func TestTailnetListenerValidation(t *testing.T) {
	ok := http.NotFoundHandler()

	for name, l := range map[string]TailnetListener{
		"no handler":      {Addr: ":8443"},
		"no port":         {Addr: "8443", Handler: ok},
		"page port":       {Addr: ":443", Handler: ok},
		"plain page port": {Addr: ":80", Handler: ok},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := NewServer(ServerConfig{
				Hostname: "kra-test", LocalAddr: "127.0.0.1:0", EnableTailscale: true,
			}, WithTailnetListener(l))
			require.Error(t, err)
		})
	}
}

// The extra port serves its own handler only: no ops endpoints and no page.
func TestTailnetListenerServes(t *testing.T) {
	k := mustNewServer(t, ServerConfig{
		Hostname: "kra-test", LocalAddr: "127.0.0.1:0", EnableTailscale: true,
	},
		WithControlURL("http://127.0.0.1:1"),
		WithTailscaleStateDir(t.TempDir()),
		WithTailnetMiddleware(noindex),
		WithTailnetListener(TailnetListener{
			Addr: ":8443",
			Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = io.WriteString(w, "api "+r.URL.Path)
			}),
			Plain: true,
		}),
	)
	api := tailnetOnLoopback(t, k, ":443", ":80", ":8443")[":8443"]
	_, stop, done := startServe(t, k)

	resp, err := testClient.Get(api + "/metrics")
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()

	b, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	require.Equal(t, "api /metrics", string(b))
	require.Equal(t, "noindex", resp.Header.Get("X-Robots-Tag"))

	stop()
	require.NoError(t, recv(t, done, "serve to return"))
}

// A middleware may refuse one handler only, so each port has its own check.
func TestTailnetListenerNilMiddlewareResultRefused(t *testing.T) {
	api := http.NewServeMux()
	k := mustNewServer(t, ServerConfig{Hostname: "kra-test", LocalAddr: "127.0.0.1:0", AuthKey: "tskey-auth-test", EnableTailscale: true},
		WithTailscaleStateDir(t.TempDir()), WithControlURL("http://127.0.0.1:1"),
		WithTailnetListener(TailnetListener{Addr: ":8443", Handler: api}),
		WithTailnetMiddleware(func(h http.Handler) http.Handler {
			if h == http.Handler(api) {
				return nil
			}

			return h
		}))

	_, _, done := startServe(t, k)
	require.ErrorIs(t, recv(t, done, "serve to return"), errNilHandler)
}

func TestTailnetListenerHostCheck(t *testing.T) {
	k := mustNewServer(t, ServerConfig{
		Hostname: "kra-test", LocalAddr: "127.0.0.1:0", EnableTailscale: true,
	}, WithTailnetHostCheck())

	src := fakeStatus{st: &ipnstate.Status{Self: &ipnstate.PeerStatus{DNSName: "kra-test.example.ts.net."}}}
	h := k.guard(src, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) }))

	for host, want := range map[string]int{
		"kra-test:8443":     http.StatusNoContent,
		"evil.example:8443": http.StatusMisdirectedRequest,
	} {
		r := httptest.NewRequest(http.MethodGet, "/", nil)
		r.Host = host
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		require.Equal(t, want, w.Code, host)
	}
}
