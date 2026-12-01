// Package render keeps rendered public pages. A page is built on its first
// request and then served from memory, with gzip and a strong ETag, until
// anything changes: the app calls Invalidate after every write, and a new
// day in the site's time zone drops every page by itself, for pages that
// say "upcoming" or "today".
package render

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/chasefleming/elem-go"
	"golang.org/x/sync/singleflight"
)

// Builder renders one page. An error (a missing event, a failing database)
// is returned to the caller and nothing is kept.
type Builder func(context.Context) (*elem.Element, error)

// Store holds the kept pages by key, usually the page's path. Keys must come
// from a bounded set: every distinct key is kept until the next drop.
type Store struct {
	now    func() time.Time
	loc    *time.Location
	lookup func(hit bool)

	mu    sync.Mutex
	pages map[string]*Page
	day   string
	// gen counts invalidations, so a render that began before one is
	// neither kept nor shared with requests that come after it.
	gen uint64

	flight singleflight.Group

	// afterMiss, when set (tests only), runs between the miss and the flight.
	afterMiss func()
}

// Option configures a Store.
type Option func(*Store)

// WithLocation sets the time zone whose midnight drops every page; the
// default (and nil) is UTC.
func WithLocation(loc *time.Location) Option {
	return func(s *Store) {
		if loc != nil {
			s.loc = loc
		}
	}
}

// WithLookupHook calls f on every Get with whether the page was kept, for a
// hit/miss metric. It runs on the request path and must be cheap.
func WithLookupHook(f func(hit bool)) Option {
	return func(s *Store) {
		if f != nil {
			s.lookup = f
		}
	}
}

// New returns an empty Store; now is the clock that decides the day, and nil
// is time.Now.
func New(now func() time.Time, opts ...Option) *Store {
	if now == nil {
		now = time.Now
	}

	s := &Store{now: now, loc: time.UTC, lookup: func(bool) {}, pages: map[string]*Page{}}
	for _, o := range opts {
		o(s)
	}

	return s
}

// Get returns the kept page for key, or builds it once, however many
// requests ask at the same time, and keeps it.
func (s *Store) Get(ctx context.Context, key string, build Builder) (*Page, error) {
	s.mu.Lock()
	if today := s.now().In(s.loc).Format(time.DateOnly); today != s.day {
		s.dropLocked()
		s.day = today
	}

	if p, ok := s.pages[key]; ok {
		s.mu.Unlock()
		s.lookup(true)

		return p, nil
	}

	gen := s.gen
	s.mu.Unlock()
	s.lookup(false)

	if s.afterMiss != nil {
		s.afterMiss()
	}

	// One caller giving up must not fail the others waiting on the render.
	ctx = context.WithoutCancel(ctx)

	v, err, _ := s.flight.Do(strconv.FormatUint(gen, 10)+" "+key, func() (_ any, err error) {
		// singleflight throws a panic into every waiter; one error with its
		// stack answers each of them and keeps it in the log.
		defer func() {
			if r := recover(); r != nil {
				err = fmt.Errorf("rendering %s: panic: %v\n%s", key, r, debug.Stack())
			}
		}()

		// The miss above and this flight are not atomic: a flight that began
		// after it may already have ended with the page kept. Any kept page
		// is at least as new as gen, as Invalidate empties the map.
		s.mu.Lock()
		p, ok := s.pages[key]
		s.mu.Unlock()

		if ok {
			return p, nil
		}

		page, err := build(ctx)
		if err != nil {
			return nil, err
		}

		p = newPage(page.Render())

		s.mu.Lock()
		if s.gen == gen {
			s.pages[key] = p
		}
		s.mu.Unlock()

		return p, nil
	})
	if err != nil {
		return nil, err
	}

	return v.(*Page), nil //nolint:forcetypeassert // the only type stored above
}

// Invalidate drops every kept page. Call it after any write that can change
// a public page.
func (s *Store) Invalidate() {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.dropLocked()
}

func (s *Store) dropLocked() {
	s.pages = map[string]*Page{}
	s.gen++
}

// Page is one rendered page, ready to send.
type Page struct {
	html, gz     []byte
	etag, gzETag string
}

func newPage(html string) *Page {
	var gz bytes.Buffer

	zw, _ := gzip.NewWriterLevel(&gz, gzip.BestCompression) // the level is valid
	_, _ = zw.Write([]byte(html))                           // a bytes.Buffer cannot fail
	_ = zw.Close()

	// Strong validators name the exact bytes sent, so each encoding hashes
	// its own body.
	return &Page{
		html:   []byte(html),
		gz:     gz.Bytes(),
		etag:   `"` + tag([]byte(html)) + `"`,
		gzETag: `"` + tag(gz.Bytes()) + `-gz"`,
	}
}

func tag(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:16])
}

// HTML is a copy of the page as rendered; the kept bytes are shared by every
// request and must not change.
func (p *Page) HTML() []byte { return bytes.Clone(p.html) }

// ServeHTTP sends the page, gzipped when the client takes it, or 304 when
// the client's copy is current. Browsers revalidate every time (no-cache):
// a page changes whenever the admin saves, so it must never go stale.
func (p *Page) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Cache-Control", "no-cache")
	h.Add("Vary", "Accept-Encoding")

	body, etag := p.html, p.etag
	if acceptsGzip(r.Header.Get("Accept-Encoding")) {
		body, etag = p.gz, p.gzETag
		h.Set("Content-Encoding", "gzip")
	}

	h.Set("ETag", etag)
	// ServeContent answers If-None-Match with 304, and HEAD and ranges.
	http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(body))
}

// acceptsGzip reports whether an Accept-Encoding header names gzip with a
// non-zero quality.
func acceptsGzip(header string) bool {
	for part := range strings.SplitSeq(header, ",") {
		name, params, _ := strings.Cut(part, ";")
		if !strings.EqualFold(strings.TrimSpace(name), "gzip") {
			continue
		}

		q, ok := strings.CutPrefix(strings.ToLower(strings.TrimSpace(params)), "q=")
		if !ok {
			return true
		}

		v, err := strconv.ParseFloat(strings.TrimSpace(q), 64)

		return err == nil && v > 0
	}

	return false
}
