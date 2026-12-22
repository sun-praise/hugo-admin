# Change: Route AI-Generated Covers Through the image_upload Plugin

## Why
Manual image uploads already prefer an `image_upload` capability plugin (e.g. Cloudflare R2) and only fall back to the article's local `pics/` directory. AI cover generation did not: both `POST /api/image/generate-cover` and the import flow's `generate_cover` step always wrote `pics/cover_<ts>.png` next to the article and referenced that relative path in frontmatter. The Hugo content repository ignores `content/**/pics/` (images live on Cloudflare R2), so a generated cover committed from hugo-admin is never deployed and the live post shows a broken image (observed on `svtter.cn/p/不被开源思想禁锢/`: cover returned 404).

While touching the fallback path, a second latent bug surfaced: when a manual upload's plugin attempt failed, the multipart reader had already been consumed to EOF, so the local fallback saved a 0-byte file.

## What Changes
- Generated covers (editor button and import flow) are uploaded through the running `image_upload` plugin first; the returned public URL is written to frontmatter. Local `pics/` save remains the fallback when no plugin is configured or the upload fails.
- The import flow writes both `cover` and `image` frontmatter fields (the editor already did), matching the content repository's cover convention.
- Manual upload rewinds the file reader before the local fallback so the saved file is complete after a plugin failure.
- `uploadViaPlugin` becomes a pure "upload and return URL" helper shared by manual upload and generated-cover upload.

## Impact
- Affected specs: `markdown-import` (AI-generated cover image requirement)
- Affected code: `internal/aigen/aigen.go`, `internal/httpapi/plugin_handlers.go`, `internal/httpapi/image_handlers.go`, `internal/httpapi/aisuite_handlers.go`, `internal/importsvc/importsvc.go`, `cmd/testplugin/main.go` (failure trigger for tests)
- API surface unchanged: `/api/image/upload`, `/api/image/generate-cover` and `/api/article/import` keep their response shapes; only the returned `url` is now a CDN URL when a plugin is available.
