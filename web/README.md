# kraweb

Convenience lib for setting up a Go web server with Prometheus and Tailscale.

Prometheus only listens on Tailscale.

`Handle` mounts on both listeners, `HandleTSOnly` on Tailscale only and
`HandleLocal` on the local listener only (`ServerConfig.LocalAddr`, which is
not loopback unless you make it so).

For a service with a tailnet-only admin:

- mount public pages with `HandleLocal`, so a third-party script on them never
  shares an origin with the admin
- mount the admin with `HandleTSOnly` behind `tsauth.Require`, and set CSP,
  `nosniff` and `Cache-Control: no-store` in an outer handler so refusals
  carry them too
- pass `WithoutOpsHandlers()`: `/quitquitquit` exits the process for any peer
  that reaches the node
- pass `WithTailnetHostCheck()`: refuses requests whose Host is not this node
  (DNS rebinding) and puts `/metrics` and statsviz behind `tsweb.Protected`
