package web

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"html"
	"log"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path"
	"strings"
	"sync"
	"time"

	"github.com/arl/statsviz"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"tailscale.com/client/tailscale" //nolint:staticcheck // SA1019: deprecated, pending migration to client/tailscale/v2
	"tailscale.com/client/tailscale/apitype"
	"tailscale.com/ipn/ipnstate"
	"tailscale.com/tsnet"
	"tailscale.com/tsweb"

	"tailscale.com/tailcfg/peercap"

	"github.com/kradalby/kra/tsauth"
)

// OpsCap is the grant that opens the ops endpoints. One name serves every
// service, because a grant's dst already says which nodes it covers.
// {"admin": true} opens all of them, {"metrics": true} only /metrics.
const OpsCap peercap.Cap = "kradalby.no/cap/ops"

type KraWeb struct {
	// hostname is the name that will be used when joining Tailscale
	hostname   string
	tsKeyPath  string
	authKey    string
	localAddr  string
	tsStateDir string

	controlURL string
	verbose    bool
	logger     *slog.Logger
	stdLogger  *log.Logger
	enableTS   bool
	// noOps leaves /who and /quitquitquit off the tailnet mux.
	noOps bool
	// hostCheck refuses tailnet requests whose Host is not this node.
	hostCheck bool
	// tsListeners are served beside :443 and :80.
	tsListeners []TailnetListener
	// localWrap and tsWrap wrap all a listener serves; nil leaves it bare.
	localWrap, tsWrap func(http.Handler) http.Handler

	mux   *http.ServeMux
	tsmux *http.ServeMux
	tsSrv *tsnet.Server
	// tsListen is tsSrv.Listen; a test swaps in loopback.
	tsListen func(network, addr string) (net.Listener, error)

	// tailnet identifies ops callers; a test swaps in a fake.
	tailnet tsauth.Tailnet
	// opsAdmin and opsMetrics are tsmux behind OpsCap.
	opsAdmin, opsMetrics http.Handler

	debugHandler *tsweb.DebugHandler
}

type Option = func(c *KraWeb)

// errNilHandler stops a server that would otherwise fall back to
// http.DefaultServeMux, where net/http/pprof registers itself ungated.
var errNilHandler = errors.New("middleware returned a nil handler")

func WithControlURL(url string) Option {
	return func(kw *KraWeb) {
		kw.controlURL = url
	}
}

func WithVerbose(b bool) Option {
	return func(kw *KraWeb) {
		kw.verbose = b
	}
}

func WithLogger(l *slog.Logger) Option {
	return func(kw *KraWeb) {
		kw.logger = l
	}
}

func WithStdLogger(l *log.Logger) Option {
	return func(kw *KraWeb) {
		kw.stdLogger = l
	}
}

func WithTailscale(b bool) Option {
	return func(kw *KraWeb) {
		kw.enableTS = b
	}
}

func WithTailscaleStateDir(dir string) Option {
	return func(kw *KraWeb) {
		kw.tsStateDir = dir
	}
}

// WithoutOpsHandlers leaves /who and /quitquitquit off the tailnet listener,
// for a service where not even an OpsCap admin should stop the process.
func WithoutOpsHandlers() Option {
	return func(kw *KraWeb) {
		kw.noOps = true
	}
}

// WithTailnetHostCheck refuses every tailnet request whose Host is not this
// node's MagicDNS name, short name or tailnet address. It keeps /debug,
// /metrics and any tailnet-only page out of reach of a browser whose DNS was
// rebound to the node's address. The ops endpoints check their Host always.
func WithTailnetHostCheck() Option {
	return func(kw *KraWeb) {
		kw.hostCheck = true
	}
}

// WithLocalMiddleware wraps the local listener's whole handler, the mux's own
// answers (404, 405, the redirect for an unclean path) included. What
// net/http sends by itself (a malformed request, OPTIONS *, 100 Continue) goes
// without. A second use replaces the first.
func WithLocalMiddleware(mw func(http.Handler) http.Handler) Option {
	return func(kw *KraWeb) {
		kw.localWrap = mw
	}
}

// WithTailnetMiddleware is WithLocalMiddleware for the tailnet listener. It
// also wraps the refusals of the host check and the ops gate, so it runs before
// them: it sees callers nobody has checked yet, and must not answer or cache
// gated pages itself.
func WithTailnetMiddleware(mw func(http.Handler) http.Handler) Option {
	return func(kw *KraWeb) {
		kw.tsWrap = mw
	}
}

// TailnetListener is one more port on the tailnet, with a handler of its own.
// The host check and the tailnet middleware cover it; Handle, HandleTSOnly
// and the ops endpoints stay off it. The policy can then give a peer this
// port and not the pages on :443.
type TailnetListener struct {
	// Addr is the port, e.g. ":8443".
	Addr    string
	Handler http.Handler
	// Plain serves HTTP without TLS, for a control server that issues no
	// certificates. WireGuard encrypts it all the same.
	Plain bool
}

func (l TailnetListener) check() error {
	host, port, err := net.SplitHostPort(l.Addr)

	switch {
	case err != nil:
		return fmt.Errorf("tailnet listener: %w", err)
	case host != "" || port == "" || port == "0":
		return fmt.Errorf("tailnet listener %q: want \":port\"", l.Addr)
	case port == "80" || port == "443":
		return fmt.Errorf("tailnet listener %q: the port is taken by Handle", l.Addr)
	case l.Handler == nil:
		return fmt.Errorf("tailnet listener %q: no handler", l.Addr)
	default:
		return nil
	}
}

// WithTailnetListener serves l beside the tailnet's :443 and :80. Repeat it
// for more ports.
func WithTailnetListener(l TailnetListener) Option {
	return func(kw *KraWeb) {
		kw.tsListeners = append(kw.tsListeners, l)
	}
}

func WithAuthKey(key string) Option {
	return func(kw *KraWeb) {
		kw.authKey = key
	}
}

// NewServer builds a fully configured KraWeb. tsnet reads its config once, on
// first Start or LocalClient, so everything it needs is settled here.
func NewServer(cfg ServerConfig, opts ...Option) (*KraWeb, error) {
	if cfg.LocalAddr == "" {
		return nil, errors.New("local listen address is required")
	}

	k := &KraWeb{
		hostname:  cfg.Hostname,
		tsKeyPath: cfg.AuthKeyPath,
		authKey:   cfg.AuthKey,
		localAddr: cfg.LocalAddr,
		logger:    slog.Default(),
		stdLogger: log.Default(),
		enableTS:  cfg.EnableTailscale,
		mux:       http.NewServeMux(),
		tsmux:     http.NewServeMux(),
	}

	for _, opt := range opts {
		opt(k)
	}

	if !k.enableTS {
		return k, nil
	}

	for _, l := range k.tsListeners {
		if err := l.check(); err != nil {
			return nil, err
		}
	}

	if k.hostname == "" {
		return nil, errors.New("tailscale hostname is required when enabling tailscale")
	}

	authKey, err := k.resolveAuthKey()
	if err != nil {
		return nil, err
	}

	logf := func(format string, args ...any) {}
	if k.verbose && k.logger != nil {
		logger := k.logger
		logf = func(format string, args ...any) {
			logger.Info(fmt.Sprintf(format, args...))
		}
	}

	k.tsSrv = &tsnet.Server{
		Hostname:   k.hostname,
		AuthKey:    authKey,
		Logf:       logf,
		ControlURL: k.controlURL,
		Dir:        k.tsStateDir,
	}

	k.tsListen = k.tsSrv.Listen
	k.tailnet = lazyTailnet{k.tsSrv}

	// A mux of their own, so one gate covers all the ops endpoints.
	ops := http.NewServeMux()
	k.debugHandler = tsweb.Debugger(ops)

	if err := statsviz.Register(ops); err == nil {
		k.debugHandler.URL("/debug/statsviz", "Statsviz (visualise go metrics)")
	} else {
		k.logger.Warn("failed to register statsviz", slog.Any("error", err))
	}

	ops.Handle("/who", http.HandlerFunc(k.handleWho))
	ops.Handle("/quitquitquit", http.HandlerFunc(handleQuit))

	k.tsmux.Handle("/debug/", ops)
	k.tsmux.Handle("/metrics", promhttp.Handler())
	if !k.noOps {
		k.tsmux.Handle("/who", ops)
		k.tsmux.Handle("/quitquitquit", ops)
	}

	// The gates wrap the whole mux and tsHandler picks by request path: a
	// caller's own pattern can outrank ours on the mux, but not get past.
	if k.opsAdmin, err = k.requireOps(k.tsmux, nil); err != nil {
		return nil, err
	}

	if k.opsMetrics, err = k.requireOps(k.tsmux, func(c tsauth.Cap) bool { return c.Admin || c.Metrics }); err != nil {
		return nil, err
	}

	return k, nil
}

// opsPath reports whether path is an ops endpoint, and whether a
// metrics-only grant opens it.
func opsPath(path string) (ops, metrics bool) {
	switch {
	case path == "/metrics":
		return true, true
	case path == "/who", path == "/quitquitquit", path == "/debug", strings.HasPrefix(path, "/debug/"):
		return true, false
	default:
		return false, false
	}
}

// requireOps puts next behind OpsCap.
func (k *KraWeb) requireOps(next http.Handler, allow func(tsauth.Cap) bool) (http.Handler, error) {
	return tsauth.Require(tsauth.Config{
		Cap: OpsCap,
		// Through k, so the gate sees a tailnet set after NewServer.
		Tailnet: opsTailnet{k},
		Allow:   allow,
		Log:     k.logger,
	}, next)
}

type opsTailnet struct{ k *KraWeb }

func (o opsTailnet) WhoIs(ctx context.Context, addr string) (*apitype.WhoIsResponse, error) {
	return o.k.tailnet.WhoIs(ctx, addr)
}

func (o opsTailnet) StatusWithoutPeers(ctx context.Context) (*ipnstate.Status, error) {
	return o.k.tailnet.StatusWithoutPeers(ctx)
}

// lazyTailnet asks tsnet for its client per request: asking in NewServer
// would start the node before the caller is ready to serve.
type lazyTailnet struct{ srv *tsnet.Server }

func (l lazyTailnet) WhoIs(ctx context.Context, addr string) (*apitype.WhoIsResponse, error) {
	lc, err := l.srv.LocalClient()
	if err != nil {
		return nil, err
	}

	return lc.WhoIs(ctx, addr)
}

func (l lazyTailnet) StatusWithoutPeers(ctx context.Context) (*ipnstate.Status, error) {
	lc, err := l.srv.LocalClient()
	if err != nil {
		return nil, err
	}

	return lc.StatusWithoutPeers(ctx)
}

func (k *KraWeb) resolveAuthKey() (string, error) {
	switch {
	case k.authKey != "":
		return strings.TrimSpace(k.authKey), nil
	case k.tsKeyPath != "":
		key, err := os.ReadFile(k.tsKeyPath)
		if err != nil {
			return "", fmt.Errorf("reading tailscale auth key: %w", err)
		}

		return strings.TrimSpace(string(key)), nil
	default:
		return "", nil
	}
}

func (k *KraWeb) handleWho(w http.ResponseWriter, r *http.Request) {
	// Only reachable over tsnet, so the server is already started.
	localClient, err := k.tsSrv.LocalClient()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)

		return
	}

	who, err := localClient.WhoIs(r.Context(), r.RemoteAddr)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)

		return
	}

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = fmt.Fprint(w, "<html><body><h1>Hello, world!</h1>\n")
	_, _ = fmt.Fprintf(w, "<p>You are <b>%s</b> from <b>%s</b> (%s)</p>",
		html.EscapeString(who.UserProfile.LoginName),
		html.EscapeString(firstLabel(who.Node.ComputedName)),
		r.RemoteAddr)
	_, _ = fmt.Fprint(w, "</body></html>")
}

func handleQuit(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	http.Redirect(w, r, "/", http.StatusTemporaryRedirect)
	os.Exit(0)
}

// DebugHandler returns the handler for the debug server.
// It can be used to add additional, application specific
// debug handlers.
// It is only available over Tailscale, and when tsnet is enabled.
func (k *KraWeb) DebugHandler() *tsweb.DebugHandler {
	return k.debugHandler
}

// Handle registers handler on both listeners. Under an ops path (/debug/…,
// /metrics, /who, /quitquitquit) the tailnet side needs OpsCap; the local
// side cannot tell callers apart and stays open.
func (k *KraWeb) Handle(pattern string, handler http.Handler) {
	k.mux.Handle(pattern, handler)
	k.tsmux.Handle(pattern, handler)
}

func (k *KraWeb) HandleFunc(pattern string, handler http.HandlerFunc) {
	k.Handle(pattern, handler)
}

// HandleLocal registers handler on the local listener only. Use it for public
// pages that load third-party scripts, so they never share an origin with a
// tailnet-only admin.
func (k *KraWeb) HandleLocal(pattern string, handler http.Handler) {
	k.mux.Handle(pattern, handler)
}

// HandleTSOnly registers handler on the tailnet listener only. A request for
// an ops path needs OpsCap whatever the pattern.
func (k *KraWeb) HandleTSOnly(pattern string, handler http.Handler) {
	k.tsmux.Handle(pattern, handler)
}

func (k *KraWeb) TailscaleLocalClient() *tailscale.LocalClient { //nolint:staticcheck // SA1019: deprecated, pending migration to client/tailscale/v2
	if k.tsSrv == nil {
		return nil
	}

	localClient, err := k.tsSrv.LocalClient()
	if err != nil {
		return nil
	}

	return localClient
}

// drainTimeout is how long in-flight requests get to finish at shutdown.
const drainTimeout = 5 * time.Second

// ListenAndServe serves until ctx is done, then drains: in-flight requests get
// drainTimeout to finish. After that it closes their connections, cancels their
// contexts and logs a warning. The tailnet node is closed last, on every return,
// so call it once. The drain skips hijacked connections: their contexts end too,
// and closing the node ends the tailnet ones.
//
// ctx does not reach the requests, or stopping would cancel the ones that are
// finishing. A handler that never finishes, such as an event stream, must watch
// ctx itself or it holds the stop for all of drainTimeout.
func (k *KraWeb) ListenAndServe(ctx context.Context) error {
	return k.serve(ctx, func() (net.Listener, error) { return net.Listen("tcp", k.localAddr) })
}

func (k *KraWeb) serve(ctx context.Context, listenLocal func() (net.Listener, error)) error {
	logger := k.logger

	if k.enableTS {
		// tsnet forbids Close before Start, and TailscaleLocalClient may have
		// started the node already: start first, so every return can close it.
		err := k.tsSrv.Start()

		// Last to run: a request being drained may still need the node.
		defer func() {
			if err := k.tsSrv.Close(); err != nil {
				logger.Warn("tailscale server shutdown error", slog.Any("error", err))
			}
		}()

		if err != nil {
			return err
		}
	}

	local := k.localHandler()
	if local == nil {
		return fmt.Errorf("local: %w", errNilHandler)
	}

	localListen, err := listenLocal()
	if err != nil {
		return err
	}
	defer func() { _ = localListen.Close() }()

	// Closing a connection does not cancel a request whose body is unread.
	requests, cutRequests := context.WithCancel(context.Background())
	defer cutRequests()

	httpSrv := k.newHTTPServer(requests, local)
	servers := []*http.Server{httpSrv}

	var serving sync.WaitGroup

	if k.enableTS {
		ts := k.tsHandler(k.tailnet)
		if ts == nil {
			return fmt.Errorf("tailnet: %w", errNilHandler)
		}

		localClient, err := k.tsSrv.LocalClient()
		if err != nil {
			return err
		}

		pages := k.newHTTPServer(requests, ts)
		servers = append(servers, pages)
		ports := []tailnetPort{{pages, ":443", localClient.GetCertificate}, {pages, ":80", nil}}

		for _, l := range k.tsListeners {
			h := k.guard(k.tailnet, l.Handler)
			if h == nil {
				return fmt.Errorf("tailnet listener %q: %w", l.Addr, errNilHandler)
			}

			port := tailnetPort{k.newHTTPServer(requests, h), l.Addr, localClient.GetCertificate}
			if l.Plain {
				port.getCert = nil
			}

			servers = append(servers, port.srv)
			ports = append(ports, port)
		}

		// Past every early return, so all that serves gets drained.
		for _, port := range ports {
			k.serveTailnet(&serving, port)
		}
	}

	logger.Info("Serving local HTTP", slog.String("addr", k.localAddr))

	localErr := make(chan error, 1)

	go func() { localErr <- httpSrv.Serve(localListen) }()

	var serveErr error

	select {
	case <-ctx.Done():
	case serveErr = <-localErr:
	}

	for _, srv := range servers {
		serving.Go(func() { drain(srv, logger) })
	}

	serving.Wait()

	return serveErr
}

func (k *KraWeb) newHTTPServer(requests context.Context, h http.Handler) *http.Server {
	return &http.Server{
		Handler:      h,
		BaseContext:  func(net.Listener) context.Context { return requests },
		ErrorLog:     k.stdLogger,
		ReadTimeout:  5 * time.Minute,
		WriteTimeout: 5 * time.Minute,
		IdleTimeout:  2 * time.Minute,
	}
}

func drain(srv *http.Server, logger *slog.Logger) {
	ctx, cancel := context.WithTimeout(context.Background(), drainTimeout)
	defer cancel()

	if err := srv.Shutdown(ctx); err != nil {
		_ = srv.Close()

		logger.Warn("http shutdown error, closed what was left", slog.Any("error", err))
	}
}

// tailnetPort is one port of the node, without TLS if getCert is nil.
type tailnetPort struct {
	srv     *http.Server
	addr    string
	getCert func(*tls.ClientHelloInfo) (*tls.Certificate, error)
}

// serveTailnet listens before it returns, then serves p in serving.
func (k *KraWeb) serveTailnet(serving *sync.WaitGroup, p tailnetPort) {
	log := k.logger.With(slog.String("hostname", k.hostname), slog.String("addr", p.addr))

	ln, err := k.tsListen("tcp", p.addr)
	if err != nil {
		log.Error("failed to listen on the tailnet", slog.Any("error", err))
		return
	}

	if p.getCert != nil {
		ln = tls.NewListener(ln, &tls.Config{GetCertificate: p.getCert})
	}

	log.Info("Serving via Tailscale", slog.Bool("tls", p.getCert != nil))

	serving.Go(func() {
		if err := p.srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Error("failed to serve on the tailnet", slog.Any("error", err))
		}
	})
}

func firstLabel(s string) string {
	s, _, _ = strings.Cut(s, ".")

	return s
}

type statusSource interface {
	StatusWithoutPeers(ctx context.Context) (*ipnstate.Status, error)
}

// localHandler is what the local listener serves.
func (k *KraWeb) localHandler() http.Handler {
	return wrap(k.localWrap, k.mux)
}

func wrap(mw func(http.Handler) http.Handler, h http.Handler) http.Handler {
	if mw == nil {
		return h
	}

	return mw(h)
}

// guard puts the host check and the tailnet middleware around h.
func (k *KraWeb) guard(src statusSource, h http.Handler) http.Handler {
	if k.hostCheck {
		h = ownHostOnly(src, k.logger, h)
	}

	return wrap(k.tsWrap, h)
}

// tsHandler is what the tailnet listener serves.
func (k *KraWeb) tsHandler(src statusSource) http.Handler {
	return k.guard(src, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Cleaned as the mux will clean it, so no spelling of an ops path
		// arrives there ungated.
		switch ops, metrics := opsPath(path.Clean("/" + r.URL.Path)); {
		case metrics:
			k.opsMetrics.ServeHTTP(w, r)
		case ops:
			k.opsAdmin.ServeHTTP(w, r)
		default:
			k.tsmux.ServeHTTP(w, r)
		}
	}))
}

// ownHostOnly asks the node for its names on every request, so a renamed node
// or a new address is honoured without a restart.
func ownHostOnly(src statusSource, log *slog.Logger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		st, err := src.StatusWithoutPeers(r.Context())
		if err != nil {
			log.ErrorContext(r.Context(), "tailnet host check: own status", slog.Any("error", err))
			http.Error(w, http.StatusText(http.StatusServiceUnavailable), http.StatusServiceUnavailable)

			return
		}

		if !tsauth.OwnHost(tsauth.RequestHost(r), st) {
			http.Error(w, http.StatusText(http.StatusMisdirectedRequest), http.StatusMisdirectedRequest)
			return
		}

		next.ServeHTTP(w, r)
	})
}
