// Package htmx writes htmx 4 attributes onto elem-go elements and reads htmx
// requests, so the attribute names are compile-checked rather than strings
// spread through the views.
//
// Values are not escaped here: elem-go (v0.37+) escapes every attribute value
// it renders, and escaping twice would make htmx read "&amp;" for "&". One
// elem-go quirk remains: a value that both starts and ends with ' is written
// single-quoted without those outer quotes, so wrap such text, e.g. in a
// sentence, before it goes into Confirm.
package htmx

import (
	"net/http"

	"github.com/chasefleming/elem-go/attrs"
)

// HX holds the hx-* attributes of one element. Only non-empty fields are
// emitted.
type HX struct {
	Get, Post, Delete string

	Target  string
	Swap    string
	Trigger string
	Include string
	// Encoding is hx-encoding, e.g. "multipart/form-data" for a file upload.
	Encoding  string
	Confirm   string
	Indicator string
	// Disabled is hx-disable: elements disabled while the request runs. It
	// needs an element with a disabled property, so on a form name the
	// control ("find button[type=submit]"), not the form.
	Disabled string
	// PushURL is hx-push-url: "true", "false" or a URL.
	PushURL string
}

// Apply writes h's attributes into p, allocating p when nil, and returns it.
func (h HX) Apply(p attrs.Props) attrs.Props {
	if p == nil {
		p = attrs.Props{}
	}

	set := func(k, v string) {
		if v != "" {
			p[k] = v
		}
	}

	set("hx-get", h.Get)
	set("hx-post", h.Post)
	set("hx-delete", h.Delete)
	set("hx-target", h.Target)
	set("hx-swap", h.Swap)
	set("hx-trigger", h.Trigger)
	set("hx-include", h.Include)
	set("hx-encoding", h.Encoding)
	set("hx-confirm", h.Confirm)
	set("hx-indicator", h.Indicator)
	set("hx-disable", h.Disabled)
	set("hx-push-url", h.PushURL)

	return p
}

// IsRequest reports whether htmx sent r. htmx 4 always sets HX-Request-Type;
// its history restore replaces the default headers, so HX-Request alone
// would miss it.
func IsRequest(r *http.Request) bool {
	return r.Header.Get("HX-Request") == "true" || r.Header.Get("HX-Request-Type") != ""
}

// IsPartial reports whether htmx wants a fragment. htmx 4 marks a request
// that targets the body as "full": its history restore on Back is one, and
// must get the whole page, so branch on this rather than on IsRequest.
// Send "Vary: HX-Request-Type" with any response that branches on it; this
// reads no other header, so that Vary is complete.
func IsPartial(r *http.Request) bool {
	return r.Header.Get("HX-Request-Type") == "partial"
}

// Redirect sends the browser to url: through HX-Redirect for an htmx
// request, which would otherwise swap the redirect target into the page,
// and with 303 See Other otherwise.
func Redirect(w http.ResponseWriter, r *http.Request, url string) {
	if IsRequest(r) {
		w.Header().Set("HX-Redirect", url)
		w.WriteHeader(http.StatusOK)

		return
	}

	http.Redirect(w, r, url, http.StatusSeeOther)
}
