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

// WithLocalMiddleware wraps everything the local listener serves, the mux's
// own answers (404, 405, the redirect for an unclean path) included.
func WithLocalMiddleware(mw func(http.Handler) http.Handler) Option {
	return func(kw *KraWeb) {
		kw.localWrap = mw
	}
}

// WithTailnetMiddleware wraps everything the tailnet listener serves: the
// mux's own answers and the refusals of the host check and the ops gate too.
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

func (k *KraWeb) ListenAndServe(ctx context.Context) error {
	logger := k.logger

	// Every return cancels, then waits out the shutdowns, so in-flight
	// requests finish before the caller can exit.
	var shutdowns sync.WaitGroup
	defer shutdowns.Wait()

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	if k.enableTS {
		if err := k.tsSrv.Start(); err != nil {
			return err
		}

		localClient, err := k.tsSrv.LocalClient()
		if err != nil {
			return err
		}

		pages := tailnetServer(k.tsHandler(localClient), k.stdLogger)
		servers := []*http.Server{pages}

		go k.serveTailnet(pages, ":443", localClient.GetCertificate)
		go k.serveTailnet(pages, ":80", nil)

		for _, l := range k.tsListeners {
			srv := tailnetServer(k.guard(localClient, l.Handler), k.stdLogger)
			servers = append(servers, srv)

			getCert := localClient.GetCertificate
			if l.Plain {
				getCert = nil
			}

			go k.serveTailnet(srv, l.Addr, getCert)
		}

		shutdowns.Go(func() {
			<-ctx.Done()
			shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()

			var draining sync.WaitGroup
			for _, srv := range servers {
				draining.Go(func() {
					if err := srv.Shutdown(shutdownCtx); err != nil && !errors.Is(err, http.ErrServerClosed) {
						logger.Warn("tailscale http shutdown error", slog.Any("error", err))
					}
				})
			}
			draining.Wait()

			if err := k.tsSrv.Close(); err != nil {
				logger.Warn("tailscale server shutdown error", slog.Any("error", err))
			}
		})
	}

	httpSrv := &http.Server{
		Handler:      k.localHandler(),
		ErrorLog:     k.stdLogger,
		ReadTimeout:  5 * time.Minute,
		WriteTimeout: 5 * time.Minute,
		IdleTimeout:  2 * time.Minute,
	}

	localListen, err := net.Listen("tcp", k.localAddr)
	if err != nil {
		return err
	}

	logger.Info("Serving local HTTP", slog.String("addr", k.localAddr))

	shutdowns.Go(func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := httpSrv.Shutdown(shutdownCtx); err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.Warn("local http shutdown error", slog.Any("error", err))
		}
	})

	if err := httpSrv.Serve(localListen); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}

	return nil
}

func tailnetServer(h http.Handler, log *log.Logger) *http.Server {
	return &http.Server{
		Handler:      h,
		ErrorLog:     log,
		ReadTimeout:  5 * time.Minute,
		WriteTimeout: 5 * time.Minute,
		IdleTimeout:  2 * time.Minute,
	}
}

type getCertificate = func(*tls.ClientHelloInfo) (*tls.Certificate, error)

// serveTailnet serves srv on addr of the node, without TLS if getCert is nil.
func (k *KraWeb) serveTailnet(srv *http.Server, addr string, getCert getCertificate) {
	log := k.logger.With(slog.String("hostname", k.hostname), slog.String("addr", addr))

	ln, err := k.tsListen("tcp", addr)
	if err != nil {
		log.Error("failed to listen on the tailnet", slog.Any("error", err))
		return
	}

	if getCert != nil {
		ln = tls.NewListener(ln, &tls.Config{GetCertificate: getCert})
	}

	log.Info("Serving via Tailscale", slog.Bool("tls", getCert != nil))

	if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Error("failed to serve on the tailnet", slog.Any("error", err))
	}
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
