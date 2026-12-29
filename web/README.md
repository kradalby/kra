# kraweb

Convenience lib for setting up a Go web server with Prometheus and Tailscale.

## Ops endpoints

`/metrics`, `/debug/*` (pprof, varz, statsviz), `/who` and `/quitquitquit` are
served on the tailnet listener only, and only to a peer that holds the
`kradalby.no/cap/ops` grant. Reaching the node is not enough.

- `{"admin": true}` opens all of them
- `{"metrics": true}` opens `/metrics` only: this is what Prometheus needs

One capability name serves every service; the grant's `dst` says which nodes
it covers.

```hujson
// Prometheus scrapes /metrics.
{
  "src": ["tag:monitoring"],
  "dst": ["tag:myservice"],
  "ip":  ["tcp:80"],
  "app": {"kradalby.no/cap/ops": [{"metrics": true}]},
},
// Operators reach /debug, /who and /quitquitquit.
{
  "src": ["group:ops"],
  "dst": ["tag:myservice"],
  "ip":  ["tcp:80", "tcp:443"],
  "app": {"kradalby.no/cap/ops": [{"admin": true}]},
},
```

Upgrading a service: first add the `app` part to the rules that already let
the scraper and the operators reach the node, then bump kra. An older kra
ignores `app`, so this order never loses a scrape. Do not give anyone new `ip`
reach before the upgrade: an older kra serves these endpoints to every peer
that reaches it. A scraper without the grant gets 403, and its target shows
as down.

A request for these paths meets the gate on the tailnet listener whichever
handler serves it, so a path you register yourself under `/debug/` is gated
too. On the local
listener `Handle` serves it to everyone, as before.

A request must also name the node as its Host (MagicDNS name, short name or
tailnet address), so `myservice:80` as a scrape target works.

## Listeners

`Handle` mounts on both listeners, `HandleTSOnly` on Tailscale only and
`HandleLocal` on the local listener only (`ServerConfig.LocalAddr`, which is
not loopback unless you make it so).

For a service with a tailnet-only admin:

- mount public pages with `HandleLocal`, so a third-party script on them never
  shares an origin with the admin
- mount the admin with `HandleTSOnly` behind `tsauth.Require`, and set CSP,
  `nosniff` and `Cache-Control: no-store` in an outer handler so refusals
  carry them too
- pass `WithoutOpsHandlers()` if not even an ops admin should stop the process
- pass `WithTailnetHostCheck()`: refuses every tailnet request whose Host is
  not this node (DNS rebinding), not only the ops endpoints

`WithTailnetListener` adds a tailnet port with a handler of its own, for an API
that some peers may reach while the pages on `:443` stay closed to them. The host
check and the tailnet middleware cover it. The server ends a response after five
minutes; a handler that waits longer lifts that with `http.ResponseController`.

To set a header on every response a handler gives, the mux's own 404, 405 and
path-cleaning redirect included, wrap the listener: `WithLocalMiddleware(mw)`
and `WithTailnetMiddleware(mw)`. Only what `net/http` sends by itself (a
malformed request, `OPTIONS *`, `100 Continue`) goes without. The tailnet one
sits outside the host check and the ops gate, so their refusals carry it too;
it must not answer or cache gated pages itself.

## Shutdown

When its context ends, `ListenAndServe` stops accepting and gives in-flight
requests five seconds to finish. It then closes the connections that are left,
cancels their request contexts, closes the tailnet node and returns. A
server is not reusable after that. The drain skips hijacked connections: their
contexts end too, and closing the node ends the tailnet ones.

Request contexts do not end when the stop begins, so ordinary requests can
finish. An event stream never finishes by itself: its handler must also return
when the service's own context ends, or every stop takes the full five seconds.
