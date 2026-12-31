<div align="center">

# GFONSECA Hook

**See every webhook hit your endpoint, live.**

A unique URL you can hand to Stripe, GitHub, Slack, or any cron — and watch every request land in a two-pane inspector with method, headers, pretty-printed body and timing. No sign-up.

[**Open hook.gfonseca.site**](https://hook.gfonseca.site)

[![CI](https://github.com/guizeira/hook/actions/workflows/ci.yml/badge.svg)](https://github.com/guizeira/hook/actions/workflows/ci.yml)
[![Security](https://github.com/guizeira/hook/actions/workflows/security.yml/badge.svg)](https://github.com/guizeira/hook/actions/workflows/security.yml)

</div>

## Why

Debugging a webhook you've never seen is the "I need a public URL *right now*" problem. You don't want to deploy. You don't want to install anything. You don't want to make an account. You just want to see what the other side is sending.

Hook is the smallest tool that answers that: click **Create endpoint**, you get a URL. Point the webhook at it. Every request streams into the viewer in real time, with the body already parsed if it's JSON.

## Features

- **Unique URLs** with 16 hex chars (64 bits of entropy) — unguessable
- **Any HTTP method**, any sub-path: `/to/{id}`, `/to/{id}/webhooks/stripe`, `/to/{id}/callback?token=x`
- **Real-time streaming** via Server-Sent Events — zero polling, auto-resync on reconnect
- **Inspector** with headers table, pretty/raw JSON toggle, syntax highlighting, click-to-copy
- **Ring buffer** of the last 100 requests per endpoint
- **Rate-limited** at 10 endpoints/hour per IP so it stays free for everyone
- **Light and dark themes**, saved per browser
- **7-day idle TTL** — endpoints that go unused expire automatically
- **Body limit** of 1 MiB per request (truncated if larger, with a flag in the UI)

## Who it's for

- You're wiring up a Stripe or GitHub webhook and need to see the shape of the payload before writing the handler.
- You're debugging why *your* signature check keeps failing — copy the raw headers + body into a curl and rerun locally.
- You're stress-testing a cron that calls out to a URL.

For actually running the webhook against your local code, see [Tunnel](https://tunnel.gfonseca.site).

## Stack

- **Backend:** Go stdlib, no external dependencies, ~400 lines
- **Storage:** in-memory. A restart wipes every endpoint — this is a debug tool, not a bus
- **Transport:** SSE (native in Go, no WebSocket library needed)
- **Frontend:** vanilla JS, no framework, ~300 lines

## Routes

| Method | Path | What it does |
|--------|------|--------------|
| `GET` | `/` | Landing |
| `POST` | `/new` | Create endpoint, 303 redirect to the viewer |
| `GET` | `/b/{id}` | Viewer HTML |
| `GET` | `/b/{id}/requests` | JSON of stored requests (initial load) |
| `GET` | `/b/{id}/stream` | SSE of new requests, live |
| `POST` | `/b/{id}/clear` | Clear the endpoint's requests |
| `DELETE` | `/b/{id}` | Delete the endpoint |
| `ANY` | `/to/{id}[/...]` | Capture a request (any method, any sub-path) |

## Run it yourself

```bash
docker compose up -d
```

Requires the external network `prod_app_network` (created by `vps-edge`) and a `.env` with `DOMAIN` set.

Or standalone:

```bash
go run .
# listens on :8080 with BASE_URL=http://localhost:8080
```

## Project layout

```
hook/
├── main.go           # Routing, SSE, janitor, graceful shutdown
├── bucket.go         # In-memory store, ring buffer, subscriber channels
├── ratelimit.go      # Per-IP rolling window on /new
├── templates/
│   ├── index.html    # Landing (hero + how-it-works + use cases + FAQ)
│   └── view.html     # Viewer, two-pane
├── static/
│   ├── style.css     # Design system + viewer layout + method badges
│   ├── theme.js
│   ├── view.js       # SSE, list, inspector, JSON pretty/raw
│   └── fonts/
├── Dockerfile
└── docker-compose.yml
```

## Part of the suite

Shares the design system with [Pastebin](https://paste.gfonseca.site), [Security Dashboard](https://security.gfonseca.site), [Password](https://password.gfonseca.site) and [Tunnel](https://tunnel.gfonseca.site) — all listed at [apps.gfonseca.site](https://apps.gfonseca.site).

## License

[MIT](LICENSE).

---

Made by [Guilherme Fonseca](https://gfonseca.site).
