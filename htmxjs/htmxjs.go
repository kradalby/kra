// Package htmxjs is the htmx script, embedded. Importing this package is
// what puts the file in a binary, so a service that does not use it does
// not carry it. The file is the npm release of htmx.org at Version
// (BSD-0-Clause) with one change, described below.
//
//	k.Handle("GET "+htmxjs.Prefix, htmxjs.Handler())
//	elem.Head(nil, htmxjs.Script())
//
// An extension must run after htmx has loaded and before htmx starts, or htmx
// overlooks its attributes. Put its script after Script, with defer and never
// async.
//
// The release starts a deferred htmx from a timer, which can fire before the
// next deferred script has run. The embedded file waits for DOMContentLoaded,
// which comes after all of them, as htmx 2 did. An update must repeat that:
// in the startup check, "loading"===document.readyState becomes
// "complete"!==document.readyState.
// See https://github.com/bigskysoftware/htmx/issues/4170.
package htmxjs

import (
	"embed"
	"net/http"
	"sync"

	"github.com/chasefleming/elem-go"
	"github.com/chasefleming/elem-go/attrs"

	"github.com/kradalby/kra/assets"
)

// Version is the htmx.org release the embedded file comes from. kra/htmx
// writes attributes for the same major version.
const Version = "4.0.2"

// Prefix is where Handler must be mounted.
const Prefix = "/_kra/htmxjs/"

const name = "htmx.min.js"

//go:embed htmx.min.js
var files embed.FS

// The embedded file is fixed at build time, so New can only fail on a
// mistake in this package, which its test catches.
var set = sync.OnceValue(func() *assets.Set {
	s, err := assets.New(files, assets.Config{Prefix: Prefix, Roots: []string{"."}})
	if err != nil {
		panic("htmxjs: " + err.Error())
	}

	return s
})

// Handler serves the script under Prefix, cached for a year by its hash.
func Handler() http.Handler { return set().Handler() }

// Script is the script tag for the page head.
func Script() elem.Node {
	return elem.Script(attrs.Props{attrs.Src: set().URL(name), attrs.Defer: "true"})
}
