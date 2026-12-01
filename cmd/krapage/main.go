package main

import (
	"context"
	"flag"
	"log"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/chasefleming/elem-go"

	"github.com/kradalby/kra/html"
	"github.com/kradalby/kra/render"
	"github.com/kradalby/kra/util"
	"github.com/kradalby/kra/web"
)

const (
	defaultHostname = "krapage"
)

var (
	tailscaleKeyPath = flag.String(
		"ts-key-path",
		util.GetEnvString("KRAPAGE_TS_KEY_PATH", ""),
		"Path to tailscale auth key",
	)

	hostname = flag.String(
		"ts-hostname",
		util.GetEnvString("KRAPAGE_TS_HOSTNAME", defaultHostname),
		"",
	)

	controlURL = flag.String(
		"ts-controlurl",
		util.GetEnvString("KRAPAGE_TS_CONTROL_SERVER", ""),
		"Tailscale Control server, if empty, upstream",
	)

	verbose = flag.Bool("verbose", util.GetEnvBool("KRAPAGE_VERBOSE", false), "be verbose")

	localAddr = flag.String(
		"listen-addr",
		util.GetEnvString("KRAPAGE_LISTEN_ADDR", "localhost:56661"),
		"Local address to listen to",
	)

	dev = flag.Bool(
		"dev",
		util.GetEnvBool("KRAPAGE_DEV", false),
		"disable tailscale",
	)
)

// page renders on first request and again each day, so the footer's year
// follows the calendar without a restart.
func page(store *render.Store, log *slog.Logger, key string, build func() (*elem.Element, error)) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p, err := store.Get(r.Context(), key, func(context.Context) (*elem.Element, error) { return build() })
		if err != nil {
			log.Error("rendering page", "path", key, "err", err)
			http.Error(w, "internal error", http.StatusInternalServerError)

			return
		}

		p.ServeHTTP(w, r)
	})
}

func main() {
	flag.Parse()

	slogger := slog.New(slog.NewTextHandler(os.Stdout, nil))
	stdLogger := slog.NewLogLogger(slogger.Handler(), slog.LevelError)

	k, err := web.NewServer(
		web.ServerConfig{
			Hostname:        *hostname,
			LocalAddr:       *localAddr,
			AuthKeyPath:     *tailscaleKeyPath,
			EnableTailscale: !*dev,
		},
		web.WithVerbose(*verbose),
		web.WithControlURL(*controlURL),
		web.WithStdLogger(stdLogger),
		web.WithLogger(slogger),
	)
	if err != nil {
		log.Fatalf("failed to create server: %v", err)
	}

	store := render.New(time.Now)
	pages := map[string]func() (*elem.Element, error){
		"/":       html.Home,
		"/about":  html.About,
		"/salary": html.Salary,
	}

	for path, build := range pages {
		k.Handle(path, page(store, slogger, path, build))
	}

	ctx, cancel := signal.NotifyContext(
		context.Background(),
		syscall.SIGINT,
		syscall.SIGTERM,
	)
	defer cancel()

	if err := k.ListenAndServe(ctx); err != nil {
		log.Fatalf("Failed to serve: %v", err)
	}
}
