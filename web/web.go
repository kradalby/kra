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
	"strings"
	"time"

	"github.com/arl/statsviz"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"tailscale.com/client/tailscale" //nolint:staticcheck // SA1019: deprecated, pending migration to client/tailscale/v2
	"tailscale.com/ipn/ipnstate"
	"tailscale.com/tsnet"
	"tailscale.com/tsweb"

	"github.com/kradalby/kra/tsauth"
)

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

	mux   *http.ServeMux
	tsmux *http.ServeMux
	tsSrv *tsnet.Server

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

// WithoutOpsHandlers leaves /who and /quitquitquit off the tailnet listener.
// /quitquitquit exits the process for any peer that can reach the node, so a
// service with an admin surface should not carry it.
func WithoutOpsHandlers() Option {
	return func(kw *KraWeb) {
		kw.noOps = true
	}
}

// WithTailnetHostCheck refuses every tailnet request whose Host is not this
// node's MagicDNS name, short name or tailnet address. It keeps /debug,
// /metrics and any tailnet-only page out of reach of a browser whose DNS was
// rebound to the node's address, and puts /metrics and statsviz behind
// tsweb.Protected, as tsweb already does for the rest of /debug.
func WithTailnetHostCheck() Option {
	return func(kw *KraWeb) {
		kw.hostCheck = true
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

	k.debugHandler = tsweb.Debugger(k.tsmux)

	if err := k.registerStatsviz(); err == nil {
		k.debugHandler.URL("/debug/statsviz", "Statsviz (visualise go metrics)")
	} else {
		k.logger.Warn("failed to register statsviz", slog.Any("error", err))
	}

	metrics := promhttp.Handler()
	if k.hostCheck {
		// The same peer and forwarded-header check /debug gets.
		metrics = tsweb.Protected(metrics)
	}
	k.tsmux.Handle("/metrics", metrics)
	if !k.noOps {
		k.tsmux.Handle("/who", http.HandlerFunc(k.handleWho))
		k.tsmux.Handle("/quitquitquit", http.HandlerFunc(handleQuit))
	}

	return k, nil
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

	if k.enableTS {
		if err := k.tsSrv.Start(); err != nil {
			return err
		}

		localClient, err := k.tsSrv.LocalClient()
		if err != nil {
			return err
		}

		tshttpSrv := &http.Server{
			Handler:      k.tsHandler(localClient),
			ErrorLog:     k.stdLogger,
			ReadTimeout:  5 * time.Minute,
			WriteTimeout: 5 * time.Minute,
			IdleTimeout:  2 * time.Minute,
			Addr:         ":80",
		}

		go func() {
			<-ctx.Done()
			shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			if err := tshttpSrv.Shutdown(shutdownCtx); err != nil && !errors.Is(err, http.ErrServerClosed) {
				logger.Warn("tailscale http shutdown error", slog.Any("error", err))
			}
			if err := k.tsSrv.Close(); err != nil {
				logger.Warn("tailscale server shutdown error", slog.Any("error", err))
			}
		}()

		// Starting HTTPS server
		go func() {
			ts443, err := k.tsSrv.Listen("tcp", ":443")
			if err != nil {
				logger.Error("failed to start https server", slog.Any("error", err))
				return
			}

			ts443 = tls.NewListener(ts443, &tls.Config{
				GetCertificate: localClient.GetCertificate,
			})

			logger.Info("Serving https via Tailscale", slog.String("hostname", k.hostname))

			if err := tshttpSrv.Serve(ts443); err != nil && !errors.Is(err, http.ErrServerClosed) {
				logger.Error("failed to start https server in Tailscale", slog.Any("error", err))
			}
		}()

		go func() {
			ts80, err := k.tsSrv.Listen("tcp", ":80")
			if err != nil {
				logger.Error("failed to start http server", slog.Any("error", err))
				return
			}

			logger.Info("Serving http via Tailscale", slog.String("hostname", k.hostname))

			if err := tshttpSrv.Serve(ts80); err != nil && !errors.Is(err, http.ErrServerClosed) {
				logger.Error("failed to start http server in Tailscale", slog.Any("error", err))
			}
		}()
	}

	httpSrv := &http.Server{
		Handler:      k.mux,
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

	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := httpSrv.Shutdown(shutdownCtx); err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.Warn("local http shutdown error", slog.Any("error", err))
		}
	}()

	if err := httpSrv.Serve(localListen); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}

	return nil
}

func firstLabel(s string) string {
	s, _, _ = strings.Cut(s, ".")

	return s
}

type statusSource interface {
	StatusWithoutPeers(ctx context.Context) (*ipnstate.Status, error)
}

// registerStatsviz mounts statsviz on the tailnet mux, behind tsweb.Protected
// under WithTailnetHostCheck.
func (k *KraWeb) registerStatsviz() error {
	if !k.hostCheck {
		return statsviz.Register(k.tsmux)
	}

	sv := http.NewServeMux()
	if err := statsviz.Register(sv); err != nil {
		return err
	}

	k.tsmux.Handle("/debug/statsviz/", tsweb.Protected(sv))

	return nil
}

// tsHandler is what the tailnet listener serves.
func (k *KraWeb) tsHandler(src statusSource) http.Handler {
	if !k.hostCheck {
		return k.tsmux
	}

	return ownHostOnly(src, k.logger, k.tsmux)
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
