# GFONSECA Hook

Inspetor de webhook em tempo real em `hook.gfonseca.site`.

Gera uma URL única, cola no serviço que dispara HTTP (Stripe, GitHub, Slack bot, cron externo…) e vê cada request chegando na tela: método, headers, body com JSON formatado, timing e IP de origem. Sem cadastro.

## Features

- **URLs únicas** com 16 hex chars (64 bits de entropia)
- **Qualquer método HTTP** em qualquer subpath (`/to/{id}`, `/to/{id}/webhooks/stripe`)
- **Streaming em tempo real** via Server-Sent Events — zero polling
- **Inspector** com headers table, body pretty-print de JSON, toggle raw/formatted
- **Ring buffer** dos últimos 100 requests por endpoint
- **Tema claro/escuro** persistido em `localStorage`
- **TTL** de 7 dias de inatividade
- **Limites:** body ≤ 1 MiB (truncado se maior), 100 req/bucket

## Design

Compartilha o DS roxo com [Pastebin](https://paste.gfonseca.site), [Security Dashboard](https://security.gfonseca.site), [Apps](https://apps.gfonseca.site) e [Password](https://password.gfonseca.site): Plus Jakarta Sans + JetBrains Mono, paleta `#7c3aed`/`#b79cff`.

## Stack

- **Backend:** Go stdlib (sem dependências externas), ~400 linhas
- **Storage:** in-memory. Restart apaga tudo — é ferramenta de debug, não de produção
- **Transport:** SSE (nativo do Go, sem websocket)
- **Frontend:** JS puro (sem framework), ~300 linhas

## Rotas

| Método | Path | Função |
|--------|------|--------|
| `GET` | `/` | Landing |
| `POST` | `/new` | Cria bucket, redirect 303 pro viewer |
| `GET` | `/b/{id}` | Viewer HTML |
| `GET` | `/b/{id}/requests` | JSON dos requests armazenados (load inicial) |
| `GET` | `/b/{id}/stream` | SSE de novos requests em tempo real |
| `POST` | `/b/{id}/clear` | Apaga requests do bucket |
| `DELETE` | `/b/{id}` | Apaga bucket inteiro |
| `ANY` | `/to/{id}[/...]` | Captura request (qualquer método, qualquer subpath) |

## Deploy

```bash
docker compose up -d
```

Precisa da rede externa `prod_app_network` (criada pela `vps-edge`) e das envs `DOMAIN` (`.env` ao lado do compose).

## Estrutura

```
hook/
├── main.go           # HTTP routing, SSE, janitor, graceful shutdown
├── bucket.go         # Store in-memory, ring buffer, pub/sub por subscriber channel
├── templates/
│   ├── index.html    # Landing (hero + how-it-works + use cases + FAQ)
│   └── view.html     # Viewer two-pane
├── static/
│   ├── style.css     # DS roxo + viewer layout + method badges
│   ├── theme.js
│   ├── view.js       # SSE, lista, inspector, JSON pretty/raw
│   └── fonts/
├── Dockerfile
└── docker-compose.yml
```
