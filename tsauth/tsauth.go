// Package tsauth lets a tailnet user into an admin surface by a Tailscale
// app capability. Reaching the node is not enough (Prometheus reaches it for
// /metrics): the caller needs a grant such as
//
//	"app": {"kradalby.no/cap/<app>": [{"admin": true}]}
//
// Every request must also name this node as its Host, so a page elsewhere
// cannot reach the admin through a rebound DNS name, and writes must come
// from the admin's own origin, so a page elsewhere cannot make a tailnet
// browser send them.
package tsauth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"reflect"
	"slices"
	"strings"

	"tailscale.com/client/tailscale/apitype"
	"tailscale.com/ipn/ipnstate"
	"tailscale.com/tailcfg"
)

// Cap is a capability grant's value. {"admin": true} lets a caller in;
// {"metrics": true} only where Config.Allow accepts it.
type Cap struct {
	Admin   bool `json:"admin"`
	Metrics bool `json:"metrics"`
}

// Tailnet is the local node as Require asks it about callers and itself:
// *local.Client in production, a fake in tests.
type Tailnet interface {
	WhoIs(ctx context.Context, remoteAddr string) (*apitype.WhoIsResponse, error)
	StatusWithoutPeers(ctx context.Context) (*ipnstate.Status, error)
}

// User is who made an admin request.
type User struct {
	// Name is for display; Login and Node are for the log.
	Name, Login, Node string
}

// Denial codes, stable for callers that put them in an API response.
const (
	CodeForbidden   = "forbidden"
	CodeWrongHost   = "wrong_host"
	CodeCrossOrigin = "cross_origin"
)

// Denial says why a request was refused. Reason is for the log only.
type Denial struct {
	Code, Reason string
	// User is whoever was identified before the refusal, if anyone.
	User User
}

// Config configures Require.
type Config struct {
	// Cap is the capability name, e.g. "kradalby.no/cap/leidenquiz".
	Cap tailcfg.PeerCapability
	// Tailnet identifies callers. Required unless Dev.
	Tailnet Tailnet
	// Dev lets every caller in as DevUser when both the connection and the
	// Host are loopback. Also check the listen address with CheckDevListen at
	// startup, so a wrong bind fails before the first request.
	Dev     bool
	DevUser User
	// Allow picks the grant values that let a caller in; nil wants Admin.
	Allow func(Cap) bool
	// Deny writes the refusal; nil writes a plain 403.
	Deny func(w http.ResponseWriter, r *http.Request, d Denial)
	// Log records every refusal; nil is slog.Default().
	Log *slog.Logger
}

var (
	errNoCap     = errors.New("tsauth: Config.Cap is required")
	errNoTailnet = errors.New("tsauth: Config.Tailnet is required outside Dev")
)

type userKey struct{}

// UserFrom returns the caller Require let in.
func UserFrom(ctx context.Context) (User, bool) {
	u, ok := ctx.Value(userKey{}).(User)
	return u, ok
}

// Require returns next behind the capability, host and origin checks.
func Require(cfg Config, next http.Handler) (http.Handler, error) {
	if cfg.Cap == "" {
		return nil, errNoCap
	}

	// A nil *local.Client (web.TailscaleLocalClient on failure) is a non-nil
	// interface that would panic on the first request.
	if !cfg.Dev && isNil(cfg.Tailnet) {
		return nil, errNoTailnet
	}

	log := cfg.Log
	if log == nil {
		log = slog.Default()
	}

	write := cfg.Deny
	if write == nil {
		write = func(w http.ResponseWriter, _ *http.Request, _ Denial) {
			http.Error(w, http.StatusText(http.StatusForbidden), http.StatusForbidden)
		}
	}

	deny := func(w http.ResponseWriter, r *http.Request, d Denial) {
		log.WarnContext(r.Context(), "tsauth: refused",
			"code", d.Code, "reason", d.Reason, "user", d.User.Login,
			"remote", r.RemoteAddr, "method", bounded(r.Method), "path", bounded(r.URL.Path))
		write(w, r, d)
	}

	csrf := http.NewCrossOriginProtection()
	csrf.SetDenyHandler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, _ := UserFrom(r.Context())
		deny(w, r, Denial{Code: CodeCrossOrigin, Reason: "cross-origin write refused", User: u})
	}))
	h := csrf.Handler(next)

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, d := identify(cfg, r)
		if d.Code != "" {
			deny(w, r, d)
			return
		}

		h.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), userKey{}, u)))
	}), nil
}

func identify(cfg Config, r *http.Request) (User, Denial) {
	ctx := r.Context()
	host := RequestHost(r)

	if cfg.Dev {
		// The Host alone is the caller's to choose: the connection itself must
		// have arrived on loopback too.
		if !arrivedOnLoopback(r) {
			return User{}, Denial{Code: CodeForbidden, Reason: "dev admin reached on a non-loopback listener"}
		}

		if !IsLoopbackHost(host) {
			return User{}, Denial{Code: CodeWrongHost, Reason: "host " + bounded(host) + " is not loopback"}
		}

		return cfg.DevUser, Denial{}
	}

	st, err := cfg.Tailnet.StatusWithoutPeers(ctx)
	if err != nil {
		return User{}, Denial{Code: CodeForbidden, Reason: "own tailnet names unknown: " + err.Error()}
	}

	if st == nil || st.Self == nil {
		return User{}, Denial{Code: CodeForbidden, Reason: "own tailnet names unknown: empty status"}
	}

	if !OwnHost(host, st) {
		return User{}, Denial{Code: CodeWrongHost, Reason: "host " + bounded(host) + " is not this node"}
	}

	who, err := cfg.Tailnet.WhoIs(ctx, r.RemoteAddr)
	if err != nil {
		return User{}, Denial{Code: CodeForbidden, Reason: "caller not identified: " + err.Error()}
	}

	// The local API answers JSON null as (nil, nil): nobody, not a crash.
	if who == nil || who.UserProfile == nil {
		return User{}, Denial{Code: CodeForbidden, Reason: "caller not identified: no user profile"}
	}

	u := User{Name: who.UserProfile.DisplayName, Login: who.UserProfile.LoginName}
	if u.Name == "" {
		u.Name = u.Login
	}

	if who.Node != nil {
		u.Node = who.Node.ComputedName
	}

	if !hasCap(who.CapMap, cfg.Cap, cfg.Allow) {
		return u, Denial{Code: CodeForbidden, Reason: "no " + string(cfg.Cap) + " grant", User: u}
	}

	return u, Denial{}
}

// HasAdminCap reports whether the grants hold {"admin": true} for name.
// A missing capability or a malformed value is no.
func HasAdminCap(cm tailcfg.PeerCapMap, name tailcfg.PeerCapability) bool {
	return hasCap(cm, name, nil)
}

func hasCap(cm tailcfg.PeerCapMap, name tailcfg.PeerCapability, allow func(Cap) bool) bool {
	if allow == nil {
		allow = func(c Cap) bool { return c.Admin }
	}

	// Value by value: grants merge across policy rules, so one malformed
	// value elsewhere must not take a good one down with it.
	return slices.ContainsFunc(cm[name], func(raw tailcfg.RawMessage) bool {
		var c Cap

		return json.Unmarshal([]byte(raw), &c) == nil && allow(c)
	})
}

// RequestHost is r's Host without port, brackets or trailing dot, lowercased.
func RequestHost(r *http.Request) string {
	host := r.Host
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	} else {
		// An IPv6 address without a port keeps its brackets in Host.
		host = strings.TrimSuffix(strings.TrimPrefix(host, "["), "]")
	}

	return strings.ToLower(strings.TrimSuffix(host, "."))
}

// IsLoopbackHost reports whether host is localhost or a loopback address.
func IsLoopbackHost(host string) bool {
	if host == "localhost" {
		return true
	}

	ip, err := netip.ParseAddr(host)

	return err == nil && ip.IsLoopback()
}

// OwnHost reports whether host names this node: its MagicDNS name, the
// short name before the first dot, or one of its tailnet addresses.
func OwnHost(host string, st *ipnstate.Status) bool {
	if st == nil || st.Self == nil {
		return false
	}

	if ip, err := netip.ParseAddr(host); err == nil {
		return slices.Contains(st.TailscaleIPs, ip)
	}

	fqdn := strings.ToLower(strings.TrimSuffix(st.Self.DNSName, "."))
	short, _, _ := strings.Cut(fqdn, ".")

	return fqdn != "" && (host == fqdn || host == short)
}

// ErrDevNotLoopback is returned by CheckDevListen.
var ErrDevNotLoopback = errors.New("dev mode serves the admin without a tailnet, so it must listen on a loopback address")

// CheckDevListen refuses a dev-mode listen address that is not loopback: the
// Host check alone would let anyone who can reach the port and set Host in.
func CheckDevListen(hostport string) error {
	host, _, err := net.SplitHostPort(hostport)
	if err != nil || !IsLoopbackHost(host) {
		return fmt.Errorf("%w: %q", ErrDevNotLoopback, hostport)
	}

	return nil
}

func arrivedOnLoopback(r *http.Request) bool {
	la, ok := r.Context().Value(http.LocalAddrContextKey).(net.Addr)
	if !ok {
		return false
	}

	ap, err := netip.ParseAddrPort(la.String())

	return err == nil && ap.Addr().Unmap().IsLoopback()
}

func isNil(t Tailnet) bool {
	if t == nil {
		return true
	}

	v := reflect.ValueOf(t)

	return v.Kind() == reflect.Pointer && v.IsNil()
}

// maxLogField bounds a caller-chosen value (path, Host, method) in the log.
const maxLogField = 128

func bounded(s string) string {
	if len(s) > maxLogField {
		return s[:maxLogField] + "…"
	}

	return s
}
