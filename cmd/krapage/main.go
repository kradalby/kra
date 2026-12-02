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
	"github.com/kradalby/kra/seo"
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

// notFound answers paths no page owns with 404, so search engines do not
// index every typo as a copy of the home page.
func notFound(store *render.Store, log *slog.Logger) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p, err := store.Get(r.Context(), "404", func(context.Context) (*elem.Element, error) { return html.NotFound() })
		if err != nil {
			log.Error("rendering page", "path", "404", "err", err)
			http.Error(w, "not found", http.StatusNotFound)

			return
		}

		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write(p.HTML())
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
	// One list feeds the routes, sitemap.xml and llms.txt, so none can miss a page.
	pages := []struct {
		seo.Page
		build func() (*elem.Element, error)
	}{
		{seo.Page{Path: "/", Title: "Home", Note: "who Kristoffer is, with profile links"}, html.Home},
		{seo.Page{Path: "/about", Title: "About me", Note: "background, work and public talks"}, html.About},
		{seo.Page{Path: "/salary", Title: "Salary transparency", Note: "salary history, for pay transparency"}, html.Salary},
	}

	k.Handle("/", notFound(store, slogger))

	sitemapPages := make([]seo.Page, len(pages))
	for i, p := range pages {
		pattern := p.Path
		if p.Path == "/" {
			pattern = "/{$}" // "/" alone would match every path
		}

		k.Handle(pattern, page(store, slogger, p.Path, p.build))
		sitemapPages[i] = p.Page
	}

	sitemap, err := seo.Sitemap(html.SiteURL, sitemapPages)
	if err != nil {
		log.Fatalf("failed to build sitemap: %v", err)
	}

	robots := seo.Robots(html.SiteURL, false)

	k.HandleFunc("/robots.txt", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = w.Write([]byte(robots))
	})
	llms := html.LLMs(sitemapPages)

	k.HandleFunc("/llms.txt", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = w.Write([]byte(llms))
	})
	k.HandleFunc("/sitemap.xml", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/xml; charset=utf-8")
		_, _ = w.Write(sitemap)
	})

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
