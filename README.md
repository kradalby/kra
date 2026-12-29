# kra

This repo contains my webpage and a couple convenience modules for go to make development of
small web services faster for my setup.

- `kra/cmd/krapage` - my webpage
- `kra/web` - http helper that returns a HTTP server listening on Tailscale and Localhost
- `kra/html` - html elements for making webpages using [elem-go](https://github.com/chasefleming/elem-go)
- `kra/render` - in-memory page cache: gzip, strong ETag, singleflight, drop on write or at midnight
- `kra/golden` - golden-file test helper for rendered HTML
- `kra/assets` - embedded files served under one prefix with content-hashed URLs
- `kra/tsauth` - Tailscale app-capability gate for tailnet-only admin pages
- `kra/htmx` - typed htmx 4 attributes and request helpers
- `kra/htmxjs`, `kra/htmxsse` - the htmx script and its SSE extension, embedded; import only what a page loads
- `kra/seo` - head tags, JSON-LD, robots.txt, sitemap.xml and llms.txt for public pages
- `kra/promrules` - Prometheus alert rules written in Go, checked against the metrics a service exports and its dashboard; its own module, so it brings only a YAML library
