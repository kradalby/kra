// Package assets serves a site's own embedded files (stylesheets, fonts,
// scripts, icons) under one prefix with content-hashed URLs, so a page can
// cache them for a year and still never see stale bytes.
package assets

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"net/http"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"
)

// Config says where the files are and how they are served.
type Config struct {
	// Prefix is where Handler is mounted, e.g. "/static/".
	Prefix string
	// Roots are directories in the FS merged into one namespace, e.g.
	// {"files", "dist"}. A name present in two roots is an error: one would
	// silently shadow the other.
	Roots []string
	// Required names must exist, e.g. the built stylesheet; Missing says how
	// to produce them.
	Required []string
	Missing  string
	// Skip leaves a file out, by its name inside its root.
	Skip func(name string) bool
	// ContentTypes adds to or overrides the built-in extension table.
	ContentTypes map[string]string
}

// Only known extensions are served; an unknown one fails New (and so every
// test) instead of being served with a guessed type.
var defaultTypes = map[string]string{
	".avif":  "image/avif",
	".css":   "text/css; charset=utf-8",
	".ico":   "image/x-icon",
	".jpg":   "image/jpeg",
	".js":    "text/javascript; charset=utf-8",
	".png":   "image/png",
	".svg":   "image/svg+xml",
	".webp":  "image/webp",
	".woff2": "font/woff2",
}

type asset struct {
	data  []byte
	hash  string
	ctype string
}

// Set is a loaded group of files.
type Set struct {
	prefix  string
	assets  map[string]asset
	fontRef *regexp.Regexp
}

var errNoPrefix = errors.New("assets: Prefix must start and end with /")

// New reads every file under cfg.Roots in fsys. Stylesheets that name other
// files by plain prefixed path are rewritten to the hashed URLs; hashing
// after the rewrite makes a font change a stylesheet change.
func New(fsys fs.FS, cfg Config) (*Set, error) {
	if !strings.HasPrefix(cfg.Prefix, "/") || !strings.HasSuffix(cfg.Prefix, "/") {
		return nil, fmt.Errorf("%w: %q", errNoPrefix, cfg.Prefix)
	}

	types := maps.Clone(defaultTypes)
	maps.Copy(types, cfg.ContentTypes)

	out := map[string]asset{}

	for _, root := range cfg.Roots {
		err := fs.WalkDir(fsys, root, func(p string, d fs.DirEntry, err error) error {
			if p == root && errors.Is(err, fs.ErrNotExist) {
				return fmt.Errorf("root %q: %w; %s", root, err, cfg.Missing)
			}

			if err != nil || d.IsDir() {
				return err
			}

			name := strings.TrimPrefix(p, root+"/")
			if cfg.Skip != nil && cfg.Skip(name) {
				return nil
			}

			ctype, ok := types[path.Ext(name)]
			if !ok {
				return fmt.Errorf("%s: no content type for %q", p, path.Ext(name))
			}

			if _, dup := out[name]; dup {
				return fmt.Errorf("%s: %q exists in two of %v", p, name, cfg.Roots)
			}

			data, err := fs.ReadFile(fsys, p)
			if err != nil {
				return err
			}

			out[name] = asset{data: data, hash: digest(data), ctype: ctype}

			return nil
		})
		if err != nil {
			return nil, err
		}
	}

	for _, name := range cfg.Required {
		if _, ok := out[name]; !ok {
			return nil, fmt.Errorf("%s missing: %s", name, cfg.Missing)
		}
	}

	cssURL := regexp.MustCompile(`url\(["']?` + regexp.QuoteMeta(cfg.Prefix) + `([^)"'?]+)["']?\)`)

	for name, a := range out {
		if path.Ext(name) != ".css" {
			continue
		}

		var missing []string

		var nested []string

		data := cssURL.ReplaceAllFunc(a.data, func(m []byte) []byte {
			ref := string(cssURL.FindSubmatch(m)[1])

			f, ok := out[ref]
			if !ok {
				missing = append(missing, ref)

				return m
			}

			// A stylesheet's own hash changes when it is rewritten here, so
			// one stylesheet naming another would pin a stale hash.
			if path.Ext(ref) == ".css" {
				nested = append(nested, ref)

				return m
			}

			return []byte("url(" + url(cfg.Prefix, ref, f.hash) + ")")
		})
		if len(missing) > 0 {
			return nil, fmt.Errorf("%s references files not embedded: %v", name, missing)
		}

		if len(nested) > 0 {
			return nil, fmt.Errorf("%s references other stylesheets, which is not supported: %v", name, nested)
		}

		out[name] = asset{data: data, hash: digest(data), ctype: a.ctype}
	}

	return &Set{
		prefix:  cfg.Prefix,
		assets:  out,
		fontRef: regexp.MustCompile(regexp.QuoteMeta(cfg.Prefix) + `[^)"'?]+\.woff2\?v=[0-9a-f]+`),
	}, nil
}

// DigestLen is the length of the ?v= hash; kra/golden masks exactly this.
const DigestLen = 12

func digest(b []byte) string {
	sum := sha256.Sum256(b)

	return hex.EncodeToString(sum[:])[:DigestLen]
}

func url(prefix, name, hash string) string { return prefix + name + "?v=" + hash }

// URL returns the cache-busting URL of a file, e.g.
// URL("site.css") = "/static/site.css?v=1a2b3c4d5e6f". Names are constants in
// the code, so an unknown one is a programming error and panics.
func (s *Set) URL(name string) string {
	a, ok := s.assets[name]
	if !ok {
		panic("assets: no embedded file " + name)
	}

	return url(s.prefix, name, a.hash)
}

// Bytes returns a copy of a file's served content, e.g. for a test that
// checks a stylesheet's fonts.
func (s *Set) Bytes(name string) ([]byte, bool) {
	a, ok := s.assets[name]
	return bytes.Clone(a.data), ok
}

// FontURLs returns the hashed URLs of the WOFF2 fonts a stylesheet uses, in
// first-use order without repeats, so a page can preload exactly those. An
// unknown stylesheet is a programming error and panics, as in URL.
func (s *Set) FontURLs(stylesheet string) []string {
	a, ok := s.assets[stylesheet]
	if !ok {
		panic("assets: no embedded stylesheet " + stylesheet)
	}

	var out []string
	for _, u := range s.fontRef.FindAllString(string(a.data), -1) {
		if !slices.Contains(out, u) {
			out = append(out, u)
		}
	}

	return out
}

// Handler serves the files; mount it as "GET <prefix>". Requests that carry
// the current hash are cached for a year; anything else (a stale or missing
// ?v=) must revalidate, so an old URL can never pin new bytes.
func (s *Set) Handler() http.Handler {
	return http.StripPrefix(s.prefix, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		a, ok := s.assets[r.URL.Path]
		if !ok {
			http.NotFound(w, r)

			return
		}

		h := w.Header()
		h.Set("Content-Type", a.ctype)
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("ETag", `"`+a.hash+`"`)

		if r.URL.Query().Get("v") == a.hash {
			h.Set("Cache-Control", "public, max-age=31536000, immutable")
		} else {
			h.Set("Cache-Control", "no-cache")
		}

		http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(a.data))
	}))
}
