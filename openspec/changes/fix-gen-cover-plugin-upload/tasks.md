## 1. Shared storage path for generated covers
- [x] 1.1 Add `aigen.Uploader` (filename, mime, article path, bytes → public URL) and `aigen.StoreGeneratedImage` that tries the uploader first and falls back to `SaveGeneratedImage` (`pics/`)
- [x] 1.2 Unit-test the three paths: no uploader, uploader success (no local file), uploader failure / empty URL (local fallback with intact bytes)

## 2. Host wiring
- [x] 2.1 Refactor `uploadViaPlugin` into a pure helper returning `(url, ok)`; add `uploadGeneratedImage` that picks the `image_upload` plugin and streams in-memory bytes
- [x] 2.2 `POST /api/image/generate-cover` stores via `StoreGeneratedImage` with the plugin uploader
- [x] 2.3 Pass the plugin uploader into `importsvc.ImageCfg.Upload` for both import modes; `generateAndAttachCover` stores via `StoreGeneratedImage` and writes `cover` + `image`
- [x] 2.4 Manual upload: rewind the multipart reader before the local fallback after a plugin failure

## 3. Testing
- [x] 3.1 testplugin: filenames containing `fail` return `Success=false` to exercise fallback; `nourl` returns success with an empty URL; `hang` never reads (ctx-timeout Send failure); `mime-` prefix echoes the received Content-Type
- [x] 3.2 Integration: plugin fails → local fallback saves the complete file (multi-chunk payload)
- [x] 3.3 Integration: generated cover with a running plugin → CDN URL and no local `pics/`
- [x] 3.4 importsvc: uploader used (cover + image = CDN URL, no local pics/); uploader failure → local pics/
- [x] 3.5 `go vet ./...` and `go test -race ./...` green

## 4. Review follow-ups
- [x] 4.1 Empty plugin URL (`success=true, url=""`) is treated as an upload failure in `uploadViaPlugin`, so manual upload also falls back locally instead of returning an empty `url`
- [x] 4.2 Rewind before the local fallback checks the `Seek` error and returns 500 instead of saving a truncated file
- [x] 4.3 Uploaded cover names include a 6-hex hash of the article path and a random suffix (`cover_<unix>_<hash><nonce>.png`) so CDN object keys cannot collide across articles generated in the same second; local fallback names are unchanged
- [x] 4.4 `uploadGeneratedImage` takes a context: editor path uses `r.Context()`, import's background cover uses `context.Background()`
- [x] 4.5 `uploadViaPlugin` enforces `posts.MaxImageSize` on the plugin path; oversize aborts and the local fallback reports the size error
- [x] 4.6 Tests for every early-return branch of `uploadViaPlugin` / `uploadGeneratedImage`, ctx-timeout Send failure, empty URL, oversize, missing Content-Type and rewind failure
