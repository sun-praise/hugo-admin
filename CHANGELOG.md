# Changelog

All notable changes to this project will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.0.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

### Added
- MCP 服务端（`POST /api/mcp`，Streamable HTTP，无状态）：基于官方 `modelcontextprotocol/go-sdk`，把文章搜索/读取与 git 状态、历史、diff、提交、推送给 Claude Code 这类外部 agent。鉴权复用 `/api/*` 守卫（Bearer API token 或会话）。`git_commit` 暂存并提交、返回 commit hash 且不推送，`git_push` 单独触发推送；另有 `git_commit_message` prompt 按当前改动起草提交信息。接入方式见 `docs/MCP.md`，需求与决策记录见 `docs/plan/mcp-support.md`。
- MCP 写文章工具：`create_post`（新建文章骨架，同日同名已存在时报错不覆盖）与 `save_post`（写入正文与 frontmatter，支持 `expected_mtime` 乐观锁与 `force` 强制覆盖，标记 `destructiveHint`）；`read_post` / `save_post` 返回数值 `mtime` 供乐观锁使用。MCP 至此共 9 个工具，说明见 `docs/MCP.md`。
- Git 页可以单独创建 commit：状态页每个改动文件旁增加「暂存 / 取消暂存」按钮，分组头可「全部暂存 / 全部取消暂存」，下方新增提交说明框与「提交」按钮（Ctrl / ⌘ + Enter），只提交已暂存内容，不触发 push；提交成功后显示新 commit 的短 hash 并可直接「推送到远程」。后端对应新增 `POST /api/git/stage`、`POST /api/git/unstage`、`POST /api/git/commit`（`{message}` → `{success, message, hash}`）三个接口。
- `/api/git/status` 改用 `core.quotePath=false`：非 ASCII 路径（如中文文件名）原样返回，之前被 git 转义成 `"\344\275\240.md"` 的条目无法再回传给 `git add`；暂存 / 取消暂存同时支持重命名条目（`old -> new` 两侧一起处理）与被 C 风格转义的路径。
- Git 状态页把未跟踪文件从未暂存列表里剔除：后端沿用 Python 语义把 `??` 条目同时计入 `unstaged` 与 `untracked`，界面此前会把同一文件显示两次（逻辑抽成 `utils/git.ts` 并配单测）。
- 暂存区为空时点提交返回明确的「暂存区为空，请先暂存要提交的文件」（`git commit` 对这种情况的提示打在 stdout，此前会得到一条空的「提交失败: 」）。

### Changed
- 最低 Go 版本从 1.24 提到 1.25（官方 MCP Go SDK 的要求）；随之升级 `golang.org/x/crypto`、`x/net`、`x/sync`、`x/sys`、`x/text`。
- AI 配置统一：frontmatter 生成、选区辅助（翻译/润色/评价）、AI 改写与对话共用设置页的 `base_url` / `model` / API Key。选区辅助从 Anthropic 兼容端点改为 OpenAI 兼容端点（`model/openai`），设置页保存 key 后无需重启服务；`AI_API_KEY` 未设置时回退到 `DEEPSEEK_API_KEY`（兼容 v2 配置），默认模型更新为 `deepseek-flash`。`AI_BASE_URL` / `AI_MODEL` 仍作为首次启动写入 `.admin/settings.json` 的默认值。

  **迁移提示**：旧配置的 `ai.base_url` 如果指向 `https://api.deepseek.com/anthropic`，请改为 OpenAI 兼容根地址（如 `https://api.deepseek.com`）；`deepseek-chat` 已在 DeepSeek 官方端点退役，读取旧设置时会自动迁移为 `deepseek-flash`（自定义/LiteLLM 端点保持原值）。

## [3.2.0] - 2026-11-27

### Fixed
- 文章列表页 / 仪表板遇到「frontmatter 没写 tags / categories」的文章会整页崩溃（`e.tags is null`）：Go 重写时 `strList()` 对缺失值返回 nil 切片，`encoding/json` 把它编成 `null`，而前端按 `string[]` 直接读 `post.tags.length` / `post.tags.slice()`（Python 版本返回的是 `[]`）。现在 `strList()` 返回非 nil 空切片、`GetPosts()` 在序列化边界再兜一层；前端把 `/api/posts` 响应统一过 `utils/posts.ts` 归一化，兼容旧后端 / 缓存里的 null。`Posts.loadFilters` 对标签、分类聚合结果也补了空数组兜底。
- 编辑器预览吞掉文章里的原生 `<iframe>` 嵌入（B 站 / YouTube 等）：marked 本就原样透传，是 DOMPurify 默认白名单把 `iframe` 及其展示属性整段剥掉。`renderMarkdown` 新增 opt-in `embeds` 选项，仅文章编辑器开启，放行 `iframe` 与 `allowfullscreen` / `frameborder` 等展示属性；`FORBID_TAGS` / `FORBID_ATTR` 显式钉住 `script` / `style` / `srcdoc`，事件属性与危险 URL 沿用 DOMPurify 默认属性 / URI 策略（上游保证，本仓库未对其行为钉单测），AIChat 等未开启的调用方行为不变。宽高都没写的嵌入在预览里按 16:9 自适应，代码块中的 iframe 仍按代码显示。
- 预览收起（或窄屏切到编辑页签）时 mermaid 在 `display:none` 容器里 `getBBox` 失效，且渲染 effect 只依赖 `[preview]`，再次展开不会重跑：改为隐藏时跳过、重新可见时重跑，用 WeakMap 保存原始图表源码，避免把已渲染的 SVG 文本当成图表定义。
- 文章封面图全部 404（#196、#197）：Go 重写时 `/content/` 静态路由缺失，Hugo static 里的封面图片不再被服务。补回 `GET /content/...` 静态路由，按扩展名白名单直接服务 Hugo `static/` 目录（封面常用的 png/jpg/webp/svg/gif/pdf 等），svg/PDF 统一带 `nosniff` 与 CSP sandbox 加固响应头。

### Added
- 新增 `posts.test.ts`（`/api/posts` 响应归一化，20 例）、Go 侧空标签序列化契约用例，以及根因复盘 `docs/development/posts-null-taxonomies-fix.md`。
- 编辑器预览栏可「收起 / 展开」：收起后桌面端编辑器占满整行、窄屏回到单栏编辑态，选择记入 localStorage（隐私模式下仅本次会话生效）。收起用 CSS 隐藏而非卸载 DOM；持久化与两栏 display 类抽成 `previewCollapse` 纯函数并配单测。
- 新增 `markdown.test.ts` / `previewCollapse.test.ts` / `mermaidSource.test.ts`（图表源码缓存逻辑）与根因复盘 `docs/development/editor-preview-embed-fix.md`。
- `run.sh` 启动时探测并打印本机与局域网访问地址，探测失败不再中断启动、兜底回退到可达地址，文案中性化（#195）。

### Changed
- 中文 README（`README.zh-CN.md`）同步 Go v3 形态：补凭据持久化与安全章节、去掉硬编码计数，与英文版结构对齐（#184）。
- CI：shellcheck pre-commit hook 排除 `.specify/` vendored 脚本。

### Security
- `/content/` 静态路由纳入会话守卫：未登录一律 401；静态服务收敛为扩展名白名单，只放行图片/字体/PDF 等静态资源类型，拒绝可执行/敏感类型；svg/PDF 响应统一加固头（`nosniff`、CSP sandbox）。`internal/httpapi` 新增 206 行契约测试钉住匿名 401、白名单外 404 与响应头（#198）。

## [3.1.0] - 2026-10-23

### Added
- 手机端适配（#174）：侧边栏 <860px 由图标栏改为抽屉导航——顶栏汉堡按钮唤出、遮罩点击/Esc/路由跳转收起、打开时锁定背景滚动；编辑器 <1024px 改为「编辑/预览」页签单栏切换，写作区固定 58vh（lg+ 双栏不变），Markdown 工具栏窄屏单行横向滚动；<640px 低频 AI 操作（生成封面/生成 Frontmatter/生成语音）收进 ✨ 弹出菜单，顶部操作按钮一行放下。

### Changed
- 触屏（pointer: coarse）点击目标加大：`.btn` 32→36px、Markdown 工具栏按钮 32→40px；输入控件统一 16px 字号，避免 iOS 聚焦时页面自动放大；viewport 增加 `viewport-fit=cover` 与 `interactive-widget=resizes-content`，AIChat 悬浮钮避让安全区。
- 顶栏窄屏紧凑化：搜索收缩为图标钮、Hugo 状态胶囊 <430px 只留圆点；Posts 头部操作按钮组允许换行（修复 390px 下溢出屏幕）、内边距/封面/复选框响应式；AIChat 面板宽度收敛进视口、触屏下会话删除按钮不再仅 hover 可见。

### CI
- coverage-profile artifact 加 retention-days 3 天（org 共享存储配额防护，见 latex-agent#6211）。

## [3.0.2] - 2026-10-16

### Added
- 管理界面接入 Umami 访问统计（analysis.sun-praise.com，website `hugo-admin`）：应用挂载后按 `location.hostname` 运行时门控动态注入——仅公网 demo 域名（`hugo-admin.sun-praise.com`）加载脚本，本地 dev / 私有实例对该分析域**零网络请求**；标签另带 `data-domains` 上报兜底与 `referrerpolicy="no-referrer"`。契约由 `internal/analytics` Go 测试钉住。CI 新增 PR 期 `__version__.py` ↔ `frontend/package.json` 一致性对账。

## [3.0.1] - 2026-10-14

### Fixed
- v3.0.1 发版时漏记 CHANGELOG，此处补记（内容为该次发布的管理端修复批次，详见对应 tag 的 commit 列表）。

## [3.0.0] - 2026-10-09

### Added
- 后端 Go 重写（与 Python 实现并行灰度）：认证（Flask session cookie 与 auth.json 凭据双向互认，双服务共享登录态）、posts 全域（frontmatter 解析/列表聚合/读写/乐观锁/发布）、git 域（status/commits/push/系统发布）、Hugo server 进程管理（日志经 SSE 实时推送）、sqlite 存储层（modernc.org/sqlite 纯 Go，与 Python 同库互读写）、AI 域（trpc-agent-go + Anthropic 兼容端点替代 claude-agent-sdk，只读工具三件套进程内注册，SSE 流式协议逐字节对齐）。
- API 契约测试体系：pytest 录制器（`RECORD_CONTRACT=1`）生成 81 条契约样本，Go 侧逐条回放比对状态码与响应体（环境字段按端点归一化）；共享 fixture 保证跨语言确定性。
- 前端实时事件层 `useEvents`：SSE（`/api/events`，Go 服务）优先，连接失败自动降级 socket.io（Python 服务）——同一份前端可连任意后端，事件名与订阅 API 完全兼容。
- `GET /api/server/logs`：历史日志 REST 端点（替代 socket `request_logs`）。
- Go 单二进制入口 `cmd/hugo-admin`：配置与 Python 侧同义（SECRET_KEY/AUTH_STORE/HUGO_ROOT/CONTENT_DIR 等），优雅停机。

### Changed
- 实时推送从 flask-socketio 迁移到 SSE（`internal/realtime` broker），`server_log` 等事件语义不变。
- `pyproject.toml` 与 `frontend/package.json` 版本号与 `__version__.py` 统一为 3.0.0（此前滞留 2.4.0）。

### Fixed
- `git_service.get_status` 对整体输出 `strip()` 会剥掉 porcelain 首行的 X 位空格（" M file"），导致首个条目丢首字符且被误判为 staged；改为逐行处理。


## [2.6.0] - 2026-09-23

### Added
- TTS 语音播报插件能力（`tts_generation`）：proto 新增可选能力服务 `TTSGenerator`（`Generate` 服务端流式 + `Delete`）；plugin_manager 新增 `get_tts_generator_stub` / `find_plugin_with_capability`；新增 TTS 代理路由 `/api/plugins/<name>/tts/generate`、`/api/plugins/<name>/tts/<audio_id>`（非法 `speed` 参数返回 400）；文章集成（读正文 → 后台任务生成 → 乐观锁写回 frontmatter `audio`，生成完成与删除均回传 `new_mtime` 保持前端 mtime 一致）；前端 Editor 增加生成语音按钮、参数面板与 `<audio>` 播放器，`audioUrl` 由 frontmatter 派生。Go 插件本体在独立仓库 `tts-gen-plugin`。见 #149。
- 文件保存乐观锁，防止并发编辑互相覆盖：两个编辑器打开同一文件、一方先保存时，另一方保存检测到 mtime 不一致，`/api/file/save` 返回 409 与当前内容，前端弹 `ConflictModal` 展示 unified diff，可选择强制覆盖或放弃。`read_file` / `read_file_with_frontmatter` 返回文件 mtime（写后用 `os.fstat` 取新值，避免 TOCTOU），`save_file` 接受 `expected_mtime`。见 #146。
- README: 顶部 badge + 单独的「Documentation」段落指向 https://sun-praise.github.io/hugo-admin/，列出核心章节直接链接。`README.md` 与 `README.zh-CN.md` 都加（保持现有英文/中文拆分的结构）。
- CI: GitHub Pages 部署 workflow（`.github/workflows/pages.yml`），main 推送 docs/mkdocs.yml 变更时自动 `mkdocs build --strict` + `actions/deploy-pages@v4` 发布到 https://sun-praise.github.io/hugo-admin/。mkdocs 依赖收进 `pyproject.toml` 的 `docs` extra 与 uv.lock（mkdocs 1.6.1 / material 9.6.8 / pymdown-extensions 10.14.3），workflow 用 `uv sync --extra docs --no-dev` + `uv run mkdocs build`，与 `test.yml` 的 Python 工具链一致；`mkdocs.yml` 新增 `site_url` 让 canonical / sitemap 指向 Pages 路径。

### Changed
- 图片存储迁移 Cloudflare R2：`post_service.list_images()` 改为从 Markdown 正文与 frontmatter 提取图片 URL（含 CDN 地址），不再扫描本地 `pics/` 目录；Editor 同时渲染 CDN 与本地路径，图片不再依赖本地存储。
- 默认图像生成模型切换为 Nano Banana 2（`gemini-3.1-flash-image-preview`）。见 #143。
- CI: GitHub Actions 升级到最新版本（checkout v7、setup-node v6、setup-python v6、cache v6、pnpm/action-setup v6、setup-uv v7、codecov v7），消除 Node.js 20 deprecation 告警。见 #147。
- 重组 mkdocs 文档结构：把 `DOCKER.md` 移入 `docs/docker.md`（保留 git 历史），新增「部署」分区（Docker 部署、Demo 服务器部署），使用指南补齐「剪贴板图片粘贴」，开发文档补齐「整体发布功能」；`docs/index.md` 改为完整文档导览页；启用 `repo_url` / `edit_uri` 与 Material 9.x 的 `content.action.{edit,view}` 特性，每页加「编辑此页」与「查看源码」按钮，页脚补 GitHub 仓库与 Docker 镜像链接。同步删除 `docs/README.md`（与根目录 `README.md` + `README.zh-CN.md` 重复、且与 `index.md` 在 mkdocs 中冲突）；`docs/development/preview-optimized.md` 是单行占位、移除。

### Fixed
- 前端构建：vite build 报 "Some chunks are larger than 500 kB after minification"（入口 chunk 1.43 MB）。① `highlight.js` 由全量引入（~190 门语法、约 1 MB min）改为官方推荐的 `lib/common` 子集（~36 门常用语言），未注册语言自动回退 plaintext；hljs v11 已移除 toml 语法，改用 ini 语法注册为 `toml` 兜底（TOML 属 INI 家族，Hugo 文章的 TOML 代码块仍有高亮）。② 页面路由改 `React.lazy` 按需分包；`Layout` 里的 `AIChat`（连带 markdown 渲染器与 highlight.js）也改懒加载——入口 chunk 1,432 kB → 236 kB（gzip 462 → 76 kB），markdown/hljs 拆为 222 kB 共享 chunk 随 Editor/AIChat 按需加载；懒加载失败（如重新部署后旧 hash chunk 404）由根级 ErrorBoundary 兜底并提示重新加载，chunk 加载期间显示加载指示。③ mermaid 内部 ~660 kB 懒加载共享 chunk 无法从应用侧再拆，`chunkSizeWarningLimit` 提至 700 kB 并注释说明；mermaid 仍仅在预览含 Mermaid 代码块时才下载，行为不变。
- mkdocs: 中文标题 anchor 不再退化成 `_1`/`_2`/`...`。`toc` 扩展用默认 slugifier 会把非 ASCII 字符 strip 掉，pages 上右侧大纲、URL 锚点全是无意义数字串（#_2 之类）。改用 `pymdownx.slugs.slugify(case=lower)` 保留 Unicode，URL 仍 URL-safe（小写 + 连字符）。影响 10 个含中文标题的 docs 页面（CACHE_USAGE / QUICKSTART / FRONTMATTER_REFACTOR / plan/demo-deployment 等）。
- 编辑器预览 mermaid 解析失败时只显示原始源码、没有任何错误提示：原实现 `api.run({ nodes, suppressErrors: true })` 静默吞掉 parse 错误，且 mermaid 自带的错误图标在当前集成下渲染不稳定（依赖内部单例状态）。改为先用 `api.parse(code)` 校验，失败时往节点注入一个带样式的「Mermaid 语法错误」`<pre>`，错误信息和定位行号直接可见。同时把预览容器 `useMemo([preview])` 化，避免 images/backlinks/loading 等无关状态变更触发 React 重新 reconcile `dangerouslySetInnerHTML`、把 mermaid 刚渲染好的 `.mermaid` 节点 detach 掉——这是「图渲染了又消失」「错误块一闪而过」的根因。复现用例：边标签里含 `[]`（如 `C1 -->|新建 Agent, messages=[]| D1[DeepSeek]`）会被 mermaid 11 当成节点形状语法导致整图 parse 失败。

### Security
- CI: pages workflow 把 `pages: write` / `id-token: write` 从 workflow 级别收到 `deploy` job 内，`build` job 只能 `contents: read`。build job 装 PyPI 包、跑 mkdocs build，不需要部署凭据；收窄后即使 build 链被攻破（恶意 mkdocs/pymdown release）也无法部署或改 Pages。zizmor 标记的 `overly broad permissions` 错误。

## [2.5.5] - 2026-06-29

### Fixed
- 镜像内 Hugo 版本过旧：Dockerfile 锁在 `0.121.1`（2023-12），跑不动现代主题——如作者自己的 Fried-Rice（`theme.toml` 要求 `min_version = 0.157.0`，用到 `hash.FNV32a` / `mod` 等 0.121 不支持的函数），admin「启动 Hugo 服务器」后 hugo 进程立即 parse fail 退出。升级到 `0.163.3`（对齐本机 dev 环境 0.163.1）。影响：jd demo 预览闭环（1313 反代到 `demo-blog.sun-praise.com`）此前 hugo server 起不来，升级后可用。见 #132。

## [2.5.4] - 2026-06-28

### Fixed
- 管理界面白屏（`run.sh` 启动后访问 :5050 空白）：PR #125 把前端产物从 `static/dist/` 搬到 `admin-ui/`（解决 Docker 下与博客 `static` 挂载冲突）后，漏了给 Flask 注册 `/admin-ui/` 静态路由，`index.html` 引用的 `/admin-ui/assets/*` 全部 404、React 不渲染。改为 `Flask(__name__, static_folder="admin-ui", static_url_path="/admin-ui")`，由原生 static 路由统一 serve；缺失文件仍 404 经 `not_found()` 返回 JSON。见 #129。

## [2.5.3] - 2026-06-28

### Fixed
- 版本号追平：v2.5.2 tag 发版时 `__version__.py` 仍是 2.5.1（PR #126 才补改到 2.5.2），本次追平到 2.5.3，`/api/version` 不再误报。


## [2.5.2] - 2026-06-28

### Fixed
- 版本号追平：`__version__.py` 此前停在 2.5.1（v2.5.2 tag 发版时漏改），追平到 2.5.2，`/api/version` 不再误报。
- admin 前端从 `/app/static/dist` 搬到 `/app/admin-ui`，根治与博客 `static` 挂载的 bind mount 冲突（见 #125）。

### Added
- 编辑器预览支持渲染 mermaid 图表：`renderMarkdown` 新增 opt-in `{ mermaid }` 选项，开启时在 marked 解析前抽出 ` ```mermaid ` 围栏块还原为 `.mermaid` 容器；Editor 预览懒加载 mermaid（dynamic import，按需加载，失败可重试）并 `api.run()` 渲染，输入变更 200ms debounce 后重渲。`securityLevel: strict`，不绕过 DOMPurify。AIChat 等未开启的调用方行为不变。

## [2.5.1] - 2026-06-28

### Fixed
- Dockerfile 漏掉前端构建：镜像内 `static/dist/` 是仓库历史残留的旧前端，导致 RequireAuth 路由守卫未生效，未登录也能看到管理界面空壳（后端 API 鉴权始终正常，未登录无法读写任何数据）。改为 multi-stage：Stage 1 `node:22-slim` 跑 `pnpm build`，Stage 2 把产物覆盖到 `/app/static/dist`。
- HEALTHCHECK 端点从 `/api/server/status`（需登录，未认证 401 导致容器永远 starting）改为 `/api/version`（免认证）。

## [2.5.0] - 2026-06-28

### Fixed
- Python 3.10 下 `PUT /api/config` 返回 400：`tomllib` 在 3.11 才进标准库，回退到 `tomli`/`tomllib` 可选导入以兼容 3.10。
- 对齐版本号：此前 `__version__.py` 停留在 2.3.0，本次追平到 2.5.0，`/api/version` 不再误报。

## [2.4.0] - 2026-06-26

### Added
- Hugo 站点配置编辑器：Settings 新增「站点配置」tab，左侧文件树列出 `config/_default/` 下所有配置文件，右侧 PrismJS TOML/YAML/JSON 语法高亮编辑器，字号可选（11–20px，localStorage 持久化），按文件单独保存。后端 `GET/PUT /api/config`（列表）与 `GET/PUT /api/config/<filename>`（按文件读写），自动检测根目录单文件 vs `config/_default/` 多文件结构，TOML/YAML/JSON 语法校验。
- Hugo 项目初始化：`/api/project/init` 一键创建 Hugo 站点，自动安装默认主题（svtter/Fried-Rice）并设为活跃项目；支持 TOML/YAML 配置格式选择。
- 持久化活跃项目路径：`ActiveProjectRegistry` 把活跃 Hugo 项目写入 `data/active_project.txt`，进程重启后仍恢复；`POST /api/project/active/reset` 清除持久化回到默认 HUGO_ROOT。
- 主题管理：`themes/` 目录扫描、子模块/复制两种安装模式、激活/预览主题；`GET/POST /api/themes*` 系列接口；主题装上后自动清理占位 `layouts/` 让主题接管渲染（含 `POST /api/project/clean-layouts` 修复旧站点）。
- Git 管理页面（`/git`）：查看最近的提交记录（含 refs 与 diffstat）与本 admin 触发的推送历史（remote/branch、commit range、成功/失败与时间）。
- 推送历史持久化到 per-repo `content/.admin/cache.db`（新增 `git_push_history` 表）；`GitService.push()` 在成功/失败时各记录一条（best-effort 捕获 from/to SHA 与 commit_count，HEAD 摘要作为 commit_message）；hugo-root 切换时为新 content 目录重建 `Database`。
- `GET /api/git/commits` 增强：单次 `git log --numstat` 调用即返回 `refs` 与 `stats`（files/insertions/deletions），`count` 钳制到 `[1, 50]`；旧字段与响应结构不变。
- 新增 `GET /api/git/pushes`（分页、倒序，参数钳制）。
- 密码登录与 API 会话守卫：`AuthService`（`data/auth.json` 持久化，werkzeug 哈希）+ `/api/auth/login|logout|me` + 全局 `install_auth_guard` 拦截未登录 `/api/*`（白名单 login/me/version）。
- 设置页改用 tab 组织（常规设置 / 主题管理 / 初始化项目 / 站点配置）。

### Fixed
- `[outputs]` 等 TOML table header 在配置编辑器里被拆成三行：Prism 的 `token table` class 与 Tailwind `.table` 工具类撞名，用 scoped `.config-editor .token { display: inline !important }` 覆盖。
- 主题装上后删除占位 `layouts/`，避免覆盖主题模板（旧版本 init 创建的「毛坯」站点可用 `/clean-layouts` 接口修复）。
- 新站点预览与文章缓存隔离，避免切换活跃项目后串数据。
- 初始化项目后立即生成 `.admin/settings.json`，新初始化站点缺少 `content/post` 时不再创建文章失败。
- 前端 eslint errors/warnings（PR #119）。
- Image paste 不再因文件名碰撞覆盖旧上传（#70）；图片上传增加 20MB 体积限制与扩展名白名单。

### Changed
- `routes/` 模块化：新增 `config_routes`、`auth_routes`、`theme_routes`、`project_init_routes`、`publish_routes` 注册函数，统一通过 `routes/__init__.py` 导出。
- `services/registry.py` 间接访问 post_service/git_service 等实例，settings 更新重建后 Blueprint 自动用新实例。
## [2.3.0] - 2026-06-16

### Added
- Inline AI edit (rewrite) in the editor: select text → floating ✨ trigger → instruction input + 4 Chinese presets (润色 / 翻译为英文 / 精简 / 详细化) → non-streaming LLM call → original-vs-revised side-by-side diff → accept replaces the selection. Backed by a new `POST /api/ai/inline-edit` endpoint and `AIService.quick_rewrite` (Claude Agent SDK with tools disabled, 10s timeout).
- Tests for the new endpoint and the `quick_rewrite` service method.

### Fixed
- Inline AI edit: cancel the pending selection-debounce timer when the popup closes, so a selection event registered while the popup was open can no longer re-arm the ✨ trigger against a stale selection after close (the "first invocation leaks into the second" residue).
- Prevent image paste from overwriting previous uploads on filename collision (#70)
- Add file size limit (20 MB) and extension whitelist for image uploads

## [2.2.0] - 2026-06-11

### Added
- Plugin system implementation (Phase 1 + Phase 2): gRPC-based extension architecture
- Plugin management UI page
- Editor image upload wired to active image plugin
- Listmonk configuration to settings page with auto-migration from `~/.config/secret.yml`
- AI assistant awareness of current page and article context
- 80 unit tests for plugin system

### Changed
- Split README into English and Chinese versions
- Add Docker installation instructions to README
- Posts pagination: wire page param and add pagination controls

### Fixed
- Extract `tool_result` text content in backend and show preview in summary
- Fix SSE chunk boundary causing `tool_result` JSON to be rendered as text
- Fix undefined `session_id` when extracting `tool_result`
- Wire `plugin_manager` into `ServiceRegistry`
- Show article title (instead of static text) on editor page
- Docker deployment: mount hugo-blog dirs, support env-var paths
- Address PR review suggestions for docker-deploy

## [2.1.1] - 2026-06-07

### Added
- Plugin system proposal (gRPC-based extension architecture) (#92)
- Frontend build check to CI workflow
- Docker image push to GHCR on main/tags
- ServiceRegistry for consistent service access across Blueprints

### Changed
- Modularize app.py routes into Flask Blueprints (#84)
- Use pnpm instead of npm in run.sh for consistency with CI

### Fixed
- Email article URL matching with normalized URL comparison (#88)
- Stale closure in Ctrl+S keyboard handler
- Stale closure in handlePaste with functional setState
- Blank-line accumulation between frontmatter and body
- Move hasChanges useMemo after frontmatter declarations

## [2.1.0] - 2026-06-04

### Added
- AI-generated cover image for articles (#54)
- AI-generated frontmatter from article content
- Collapsible sidebar with icon-only mode
- Progress bar for cover generation, image field support, and cover preview in drawer

### Changed
- Compact toolbar to icon-only buttons with tooltips
- Switch CI review to multi-review@v3 action

### Fixed
- Parse OpenRouter image from message.images field
- Raise frontmatter and backlinks drawer z-index above AI chat button
- Don't overwrite title/draft in AI frontmatter gen
- Review feedback and in-memory cache for frontmatter gen
- Address PR #65 review feedback

## [2.0.0] - 2026-06-03

### Added
- Migrate frontend from Jinja2 templates to React + Vite SPA
- Apply Warm Editorial design system
- Add SPA route tests for React migration
- Implement bidirectional article links (#32)
- Add frontmatter drawer editor with side panel UI
- Add datetime-local picker for frontmatter date fields
- Add Hugo server URL configuration in settings page
- Add post list refresh cache button
- Display local and LAN IP addresses on startup
- Add Python logging configuration with app.log

### Changed
- Switch CI review model from glm-5.1 to deepseek-v4-flash
- Remove obsolete Jinja2 templates
- Align PostsResponse type with backend API format
- Expand backlink search scope with popup search UI
- Normalize ref target_path to strip leading /
- Replace print with logger throughout codebase
- Hugo config validation now supports config/_default/ directory structure

### Fixed
- Give textarea a white background to match the preview pane
- Show 已发布 for published articles (API field mismatch: is_draft vs is_published)
- Strip frontmatter robustly on read/save to prevent duplication
- Disable publish button when article is already published
- Auto-append Hugo port when server_url omits it
- Replace deprecated bg-opacity-* with Tailwind v4 slash syntax
- Fix Hugo server baseURL hardcoding for Docker environments (#37)
- Set HUGO_SERVER_BASE_URL default to 0.0.0.0 for container accessibility
- Prevent Ctrl+V paste image duplication
- Fix frontmatter date serialization causing Hugo parse failures
- Fix frontmatter drawer z-index to sit above AI assistant
- Fix Hugo shortcode syntax conflicting with Jinja2 template parsing
- Fix cover image not displaying due to stale cache
- Fix path inconsistency in cache_service incremental updates

## [1.4.1] - 2026-04-29

### Fixed
- Persist cache across restarts (#34)
- Resolve path inconsistency and improve incremental update in cache_service
- Remove `.resolve()` from invalidate_post for path consistency
- Extract POST_SUBDIR constant, batch DB query, replace print with logger, add edge-case tests

### Known Issues
- #36 上传图片后文章列表不显示封面图

## [1.4.0] - 2026-04-15

### Added
- Cover image display in post list and dashboard recent posts (#26, #27)
- GitHub icon link in sidebar footer (#29)
- Docker image build workflow for GitHub Actions
- Auto-read version from `__version__.py` in sidebar (#31)

### Changed
- AI assistant is now read-only with current article context injected (#28)
- Docker image tag updated to `svtter/hugo-admin`

## [1.3.0] - 2026-04-07

### Added
- Added a dedicated settings page with Hugo base directory configuration.
- Added AI chat session management and history support for chat continuity.
- Added REST endpoints and UI for managing chat sessions.

### Changed
- Reworked settings interactions from popup-based UI to a dedicated settings page.
- Moved AI configuration from environment-only settings into the sidebar/settings page.
- Integrated pre-commit checks into CI and applied automated style fixes.

### Fixed
- Fixed a settings service variable scope issue that could raise `UnboundLocalError`.
- Fixed settings sidebar interactions and Docker/CI reliability issues.
- Improved config storage and validation robustness.

## [1.2.1] - 2026-01-24

### Added
- Email push notification integration (#9)
- Migrated from PydanticAI to Claude Agent SDK with DeepSeek support

### Changed
- Migrated dependencies to pyproject.toml for uv sync compatibility

## [1.2.0] - 2026-01-10

### Added
- Clipboard image paste functionality in editor
- OpenSpec support for project planning and changes
- AI chat assistant with tool calling capabilities

### Fixed
- AI tool calls streaming response handling
- SSE stream termination and loading state resets
- Standardized date format to RFC3339 with timezone
- Socket.IO port and server log display issues

## [1.1.1] - 2025-11-26

### Fixed
- Added missing 404.html and 500.html error page templates for better error handling

## [1.1.0] - 2025-11-26

### Added
- System publish feature for git commit and push functionality
- Visual status indicators for post publication state
- Bulk publishing operations for managing multiple posts
- Markdown preview functionality in the editor
- Documentation site configuration with MkDocs

### Changed
- Optimized preview functionality
- Improved Socket.IO connection port handling
- Enhanced posts.html bulk operation toolbar layout

### Fixed
- Fixed tags and categories displaying as 0 in the dashboard
- Fixed Socket.IO connection port issues

## [1.0.1] - 2025-11-26

### Added
- 新增文档站点配置 (mkdocs.yml) 支持 MkDocs 文档框架
- 在 docs 目录中创建站点首页 (index.md)
- 新增发布文章功能文档
- 新增版本跟踪文件 (__version__.py)

### Changed
- 将技术文档从根目录移动到 docs 目录进行集中管理
  - 移动了7个技术文档文件到 docs 目录
  - 保持了文档的完整性和可访问性
- 优化了文档管理结构，便于维护和导航
- 优化预览功能相关修改

## [1.0.0] - 2025-11-05

### Added
- Initial release of Hugo Blog Web Management Interface
- Dashboard with blog statistics (total posts, tags, categories)
- Post management with search, filter, and pagination
- Online Markdown editor with auto-save detection
- Hugo server control panel with real-time logs via WebSocket
- File browser and editor with path security checks
- Create new posts with interactive form
- Real-time server status monitoring
- Responsive UI with Tailwind CSS and Alpine.js
- Support for both `.md` files and `.md/index.md` directory structures

### Changed
- **[BREAKING]** Refactored frontmatter parsing to use `python-frontmatter` library
  - Replaced manual YAML parsing with professional library
  - All field types are now guaranteed (no more `None` values)
  - Reduced code complexity by 40% (~70 lines → ~30 lines)
- Improved path resolution to support both absolute and relative paths
- Enhanced date field handling (unified to string format: `YYYY-MM-DD HH:MM:SS`)
- Simplified tag/category handling (always returns list, never `None`)

### Fixed
- Fixed article count discrepancy (629 → 550 articles)
  - Issue: `rglob("*.md")` matched both files and directories
  - Solution: Added `is_dir()` check to skip `.md` directories
- Fixed navigation sidebar alignment issues
  - Issue: Tailwind CSS `@apply` directive not working in CDN version
  - Solution: Converted to standard CSS with `display: flex` and `align-items: center`
- Fixed Flask-SocketIO compatibility issue
  - Issue: New version requires explicit `allow_unsafe_werkzeug=True`
  - Solution: Added parameter to `socketio.run()`
- Fixed date field type inconsistency
  - Issue: Some posts had `datetime` objects, others had strings
  - Solution: Unified to string format in `_get_date_field()` helper
- Fixed `None` value errors in tags/categories iteration
  - Issue: Some posts had `None` instead of empty lists
  - Solution: Added `_get_list_field()` helper to guarantee list type
- Fixed relative path calculation for absolute file paths
  - Issue: `relative_to()` failed when mixing absolute and relative paths
  - Solution: Added fallback logic to extract path from string

### Dependencies
- Flask 3.0.0
- flask-socketio 5.3.5
- psutil 5.9.6
- PyYAML 6.0.1
- **python-frontmatter 1.1.0** (new)

### Technical Details

#### BlogPost Class Improvements
```python
# New helper methods for type safety
_get_string_field()   # Ensures string output
_get_date_field()     # Converts datetime to string
_get_list_field()     # Ensures list output, handles string/None
```

#### Type Guarantees
After parsing, all BlogPost instances guarantee:
- `title`: `str` (empty string if missing)
- `description`: `str` (empty string if missing)
- `date`: `str` in format `YYYY-MM-DD HH:MM:SS`
- `tags`: `list[str]` (empty list if missing, never `None`)
- `categories`: `list[str]` (empty list if missing, never `None`)
- `content`: `str` (Markdown content)
- `excerpt`: `str` (first 100 characters)

#### Statistics
- Successfully parses 550 blog posts
- Indexes 328 unique tags
- Indexes 87 unique categories
- Supports mixed content structure:
  - 419 posts as direct `.md` files
  - 131 posts as `.md/index.md` directories

### Security
- Server binds to `127.0.0.1` by default (localhost only)
- File operations restricted to `content/` directory
- Path traversal protection with `_is_safe_path()` validation
- No authentication required (designed for personal use)

### Documentation
- README.md - Project overview and features
- QUICKSTART.md - Quick start guide
- FIX_SUMMARY.md - Detailed bug fixes
- FRONTMATTER_REFACTOR.md - Refactoring details
- TEST_REPORT.md - Comprehensive test results

### Known Limitations
- Single user only (no authentication system)
- No real-time collaboration support
- No Markdown preview (planned for future release)
- No image upload management (planned for future release)

---

## Version History

### [1.0.0] - 2025-11-05
First stable release with core features:
- Article management (browse, search, edit)
- Hugo server control
- Real-time WebSocket logs
- Type-safe frontmatter parsing

---

## Migration Guide

### Upgrading from Development Version

If you were using the development version before 1.0.0:

1. **Install new dependency:**
   ```bash
   pip install python-frontmatter==1.1.0
   ```

2. **No data migration needed:**
   - Existing blog posts work without changes
   - The new parser is backward compatible

3. **API compatibility:**
   - All existing API endpoints remain unchanged
   - BlogPost class interface is backward compatible
   - Only internal implementation changed

### Breaking Changes

None for external users. The API surface remains the same.

Internal changes (if you extended the code):
- `BlogPost._parse_file()` method signature changed
- Manual YAML parsing removed in favor of `python-frontmatter`
- Added three new helper methods (see Technical Details above)

---

## Credits

- **Framework:** Flask, Flask-SocketIO
- **Frontend:** Alpine.js, Tailwind CSS
- **Parsing:** python-frontmatter
- **Process Management:** psutil

---

## Links

- [Repository](https://github.com/your-repo/hugo-blog-admin)
- [Issue Tracker](https://github.com/your-repo/hugo-blog-admin/issues)
- [Hugo Documentation](https://gohugo.io/documentation/)
- [python-frontmatter](https://github.com/eyeseast/python-frontmatter)

---

## Footnotes

[Keep a Changelog]: https://keepachangelog.com/en/1.0.0/
[Semantic Versioning]: https://semver.org/spec/v2.0.0.html
