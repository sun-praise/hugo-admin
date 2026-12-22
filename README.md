# Hugo Admin

[![License](https://img.shields.io/github/license/sun-praise/hugo-admin)](LICENSE)
[![Go](https://img.shields.io/badge/go-1.25%2B-00ADD8)](https://go.dev/)
[![Coverage](https://codecov.io/gh/sun-praise/hugo-admin/graph/badge.svg)](https://codecov.io/gh/sun-praise/hugo-admin)
[![Hugo](https://img.shields.io/badge/hugo-compatible-ff4088)](https://gohugo.io/)
[![Documentation](https://img.shields.io/badge/docs-mkdocs--material-blue)](https://sun-praise.github.io/hugo-admin/)

[中文](README.zh-CN.md) | English

> **Version Notice**
>
> - **`main` (v3)** — Active development. Backend fully rewritten in **Go**
>   (single binary, gRPC plugins, SSE realtime). This is the branch you want.
> - **`v2`** — The previous Python/Flask implementation, kept in
>   **maintenance mode** (security fixes only, no new features). The full
>   Python history lives there; see the
>   [v2 → v3 migration notes](#v2--v3-migration) below.

## Screenshot

![Hugo Admin Dashboard](screenshot.png)

## Features

- **📊 Dashboard**: Overview of blog statistics and quick actions
- **📝 Post Management**: Browse, search, and filter posts by category and tags
- **✏️ Markdown Editor**: Online editing with optimistic locking, clipboard image paste, AI frontmatter suggestions, TTS generation
- **🚀 Hugo Server Control**: Start/stop Hugo dev server with real-time logs (SSE)
- **🔍 Advanced Search**: Full-text search with category and tag filtering
- **⚡ Real-time Updates**: SSE-based live event streaming
- **🔐 Password Login**: Single-admin authentication gates every API and the realtime channel
- **🔌 Plugin System**: Extend hugo-admin with gRPC-based plugins — see [`proto/plugin.proto`](proto/plugin.proto)
- **🤖 AI Assistant**: Blog-aware chat, inline rewrite, article import with AI-enriched frontmatter and cover generation
- **📧 Email Push**: Push latest posts to subscribers via listmonk
- **🎨 Theme Management**: Discover, install, preview, and activate Hugo themes
- **🧩 MCP Server**: Let Claude Code and other agents search/read posts and inspect, commit, or push git changes — see [MCP Server](#mcp-server)

## Tech Stack (v3)

- **Backend**: Go 1.25+ — standard library `net/http`, `modernc.org/sqlite` (CGO-free), `grpc-go`, `trpc-agent-go`, `modelcontextprotocol/go-sdk`
- **Frontend**: React + TypeScript + Vite + Tailwind CSS
- **Realtime**: Server-Sent Events (`/api/events`), automatic fallback to Socket.IO when connecting to a v2 backend
- **Storage**: SQLite (shared schema with v2), YAML frontmatter files
- **Plugins**: gRPC subprocesses with Fernet-encrypted config (key shared with v2)

## Quick Start

```bash
# Build frontend
cd frontend && pnpm install && pnpm build && cd ..

# Build & run (defaults: port 5050, auth store data/auth.json)
go build -o hugo-admin ./cmd/hugo-admin
./hugo-admin

# Or via environment:
AUTH_STORE=/path/to/auth.json \
HUGO_ROOT=/path/to/blog \
CONTENT_DIR=/path/to/blog/content \
PORT=8961 ./hugo-admin
```

### Docker

```bash
docker build -f Dockerfile-go -t hugo-admin-go .
# Mount /app/data so credentials survive container rebuilds (otherwise
# the container falls back to the default admin/admin on every recreate)
docker run -p 5050:5050 -v ~/.hugo-admin:/root/.hugo-admin -v ~/.hugo-admin/data:/app/data \
  -v /path/to/blog:/blog -e HUGO_ROOT=/blog hugo-admin-go
```

### Configuration

| Env | Default | Description |
|-----|---------|-------------|
| `PORT` | `5050` | HTTP listen port |
| `SECRET_KEY` | dev default | Session signing key (same semantics as v2) |
| `AUTH_STORE` | `data/auth.json` | Credential file (werkzeug-compatible hashes) |
| `HUGO_ROOT` | cwd | Hugo site root |
| `CONTENT_DIR` | `<HUGO_ROOT>/content` | Content directory |
| `ADMIN_USERNAME` / `ADMIN_PASSWORD` | `admin` / `admin` | Bootstrap admin account |
| `API_TOKEN` | empty | Bearer auth for machine clients (admin API and the `/api/mcp` MCP endpoint); empty disables |
| `HUGO_SERVER_BASE_URL` | `http://0.0.0.0:1313` | Public URL of the Hugo preview server |
| `ADMIN_UI_DIR` | `admin-ui` | Built frontend assets directory |
| `AI_API_KEY` | — | AI provider key fallback; can also be set in Settings → AI. Shared by frontmatter, selection assist, rewrite and chat. `DEEPSEEK_API_KEY` is accepted as a v2-compatible fallback |
| `AI_BASE_URL` / `AI_MODEL` | DeepSeek defaults | Initial AI provider settings written to `.admin/settings.json` |
| `OPENROUTER_API_KEY` | — | Cover image generation |

## MCP Server

hugo-admin ships an MCP (Model Context Protocol) server, so agents such as
Claude Code can work on the blog directly: search, read, create and edit posts,
inspect git changes, write a commit message and commit it.

- **Endpoint**: `POST /api/mcp` (Streamable HTTP, stateless)
- **Auth**: the same guard as the admin API — `Authorization: Bearer <API token>`
  (generate one on the Settings page under 「API 访问」, or set `API_TOKEN`) or a browser session
- **Tools**: `search_posts`, `read_post`, `create_post` (new post skeleton,
  never overwrites), `save_post` (write body + frontmatter, with `expected_mtime`
  optimistic locking and `force`), `git_status`, `git_log`, `git_diff`,
  `git_commit` (stage + commit, never pushes), `git_push` (pushes, which usually
  triggers site deployment) — plus the `git_commit_message` prompt that drafts a
  commit message from the current changes

```bash
claude mcp add --transport http hugo-admin http://127.0.0.1:5050/api/mcp \
  --header "Authorization: Bearer <your token>"
```

Then in Claude Code, for example after editing a post:

> Look at the current changes with hugo-admin, write a commit message in the
> repo's usual style and commit them. Don't push.

See [docs/MCP.md](docs/MCP.md) for other clients, tool details and the security model.

## v2 → v3 Migration

The v3 backend is a line-by-line behavioral port of v2, verified by an
API contract suite (`contracts/api_samples.jsonl`) replayed against the
Go implementation in CI. Key compatibility guarantees:

- **Session cookies are interchangeable** — a browser logged into v2 is
  logged into v3, and vice versa (same itsdangerous HMAC scheme).
- **`auth.json` credentials are shared** — werkzeug scrypt/pbkdf2 hashes
  verified by both implementations.
- **SQLite is shared** — push history and chat sessions written by one
  implementation are readable by the other (`~/.hugo-admin/` Fernet key
  likewise shared for plugin config).
- **The frontend runs against either backend** — the realtime layer prefers
  SSE (v3) and falls back to Socket.IO (v2) automatically.

Known behavioral differences (documented in commit messages):

- Changing the Hugo root in Settings requires a service restart in v3
  (v2 hot-swapped service instances).
- `save_file` YAML output uses yaml.v3 (double-quoted strings, indented
  block lists) vs PyYAML — semantically equivalent, Hugo parses both.
- The posts cache is a direct filesystem scan (no SQLite cache layer);
  `/api/cache/stats` reports live counts.

## Development

```bash
go build ./... && go vet ./...
go test ./... -count=1              # all packages, includes contract replay

# Record new API contract samples (requires a v2 checkout for the pytest recorder):
# RECORD_CONTRACT=1 CONTRACT_OUT=contracts/api_samples.jsonl pytest tests/

cd frontend && pnpm build           # rebuild admin-ui
```

## Security

- First start bootstraps a default `admin/admin` account (override with
  `ADMIN_USERNAME`/`ADMIN_PASSWORD`) — change the password immediately after login.
- Passwords are stored salted-hashed in the credential file (default
  `data/auth.json`); a corrupt/unreadable file aborts startup (fail closed),
  the admin account is never silently reset.
- File operations are confined to `CONTENT_DIR` with path-traversal protection.
- The server listens on all interfaces (`Addr: ":PORT"`); set a strong
  `SECRET_KEY` and put the service behind a reverse proxy in production.
- The MCP endpoint (`/api/mcp`) sits behind the same auth guard. An API token
  lets an agent commit and push, so treat it like the admin password;
  `git_commit` never pushes — `git_push` does and normally triggers deployment.

## License

Apache-2.0 — see [LICENSE](LICENSE)
