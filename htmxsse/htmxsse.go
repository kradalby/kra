// Package htmxsse is the htmx server-sent events extension, embedded. Importing this package is
// what puts the file in a binary, so a service that does not use it does
// not carry it. The file is the npm release of htmx.org at Version, unchanged
// (BSD-0-Clause).
//
//	k.Handle("GET "+htmxsse.Prefix, htmxsse.Handler())
//	elem.Head(nil, htmxjs.Script(), htmxsse.Script())
//
// The order matters: the extension needs htmx to be loaded when it runs. htmxjs
// makes htmx start only after it has run.
package htmxsse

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
const Prefix = "/_kra/htmxsse/"

const name = "hx-sse.min.js"

//go:embed hx-sse.min.js
var files embed.FS

// The embedded file is fixed at build time, so New can only fail on a
// mistake in this package, which its test catches.
var set = sync.OnceValue(func() *assets.Set {
	s, err := assets.New(files, assets.Config{Prefix: Prefix, Roots: []string{"."}})
	if err != nil {
		panic("htmxsse: " + err.Error())
	}

	return s
})

// Handler serves the script under Prefix, cached for a year by its hash.
func Handler() http.Handler { return set().Handler() }

// Script is the script tag for the page head. Place it after htmxjs.Script.
func Script() elem.Node {
	return elem.Script(attrs.Props{attrs.Src: set().URL(name), attrs.Defer: "true"})
}
