# MCP 支持：需求记录与任务清单

> 需求提出：svtter（2026-12-16）。做法：先把需求落成本文件，再按「任务清单」逐项执行；
> 每完成一项就在清单里勾选，并在末尾「验证记录」登记证据。

## 需求原话

> 增加 mcp 支持。方向是
>
> > MCP 服务端（把文章搜索、读取、git 等能力提供给 Claude Code 这类外部 agent）：trpc-agent-go 的这两个包都是客户端侧，服务端要另外接 trpc-mcp-go 或官方 github.com/modelcontextprotocol/go-sdk。
>
> 另外，我还希望支持 git 信息创建和 commit；当我在修改文章后，我无法直接生成一个 commit。因此需要这个能力。

> mcp 支持方面，不要忘记更新 readme.md。我建议你把我说的记录到文档，然后一个个做。

## 需求拆解

| 编号 | 需求 | 出处 |
|---|---|---|
| R1 | MCP 服务端：用 Streamable HTTP 端点，把文章搜索、读取、git 等能力提供给 Claude Code 这类外部 agent | 原话第 1 段 |
| R2 | 提交信息创建 + commit：文章修改后能直接生成一个 commit，不必经由「发布」一步推到远端 | 原话第 2 段 |
| R3 | README.md 补充 MCP 支持说明（`README.md` 与 `README.zh-CN.md` 同步） | 原话第 3 段 |
| R4 | 需求先落文档，任务逐项执行 | 原话第 3 段 |

「git 信息创建」按「提交信息（commit message）创建」理解：agent 先看 diff 和历史提交，
自己写提交信息，再调用提交工具。如果你指的是别的意思（例如提交者身份），请指出。

## 现状

- 内置 AI 助手的工具是进程内注册的 function tool（`internal/ai/ai.go`），不对外暴露。
- 仓库里没有 MCP 依赖，也没有 MCP 端点（唯一的 "MCP" 字样是 `poc/main.go` 的一句注释）。
- 已有机器鉴权通道：`Authorization: Bearer <API_TOKEN>` 可通过 `/api/*` 守卫
  （token 来自设置页 `security.api_token`，回退环境变量 `API_TOKEN`）。
- git 侧已有 `status` / `add -A` / `commit` / `push`，但 add + commit + push 捆在「发布」里，
  没有单独的「暂存并提交、不推送」能力，也拿不到新 commit 的 hash。

## 方案决策

| 项 | 决定 | 理由 |
|---|---|---|
| SDK | 官方 `github.com/modelcontextprotocol/go-sdk` v1.9.1 | v1 稳定 API；支持协议 2026-07-28（Claude Code 新运行时优先协商这个版本）。`trpc-mcp-go` 仍是 v0.0.x，不选 |
| Go 版本 | `go.mod` 的 go 指令 1.24 → 1.25.0 | go-sdk 要求 go 1.25.0；CI 与 `Dockerfile-go` 已是 Go 1.26 |
| 端点 | `POST /api/mcp`（Streamable HTTP，无状态模式） | 无状态：服务重启后客户端无需重新握手，长驻进程不积压会话 |
| 鉴权 | 复用现有 `/api/*` 守卫：Bearer token 或会话 cookie | 不新增鉴权机制；Claude Code 用 `--header "Authorization: Bearer <token>"` |
| 仓库范围 | git 工具只操作 `HUGO_ROOT` 指向的站点仓库，不接受调用方指定路径 | 沿用官方 git server 的「固定仓库」做法，越界无从谈起 |
| 提交语义 | `git_commit(message, paths?)`：给了 paths 只提交这些路径（`--only`），不给则暂存全部改动 | 与「发布」的 add -A 一致；指定路径时不动其他已暂存内容 |
| 推送 | 单独的 `git_push` 工具，`git_commit` 不推送 | 推送会触发远端构建，必须是一个显式动作 |

工具清单：

| 工具 | 读写 | 说明 |
|---|---|---|
| `search_posts` | 读 | 按关键词 / 标签 / 分类搜索文章，分页 |
| `read_post` | 读 | 读文章正文与 frontmatter；路径限定在内容目录内 |
| `git_status` | 读 | 分支 + staged / unstaged / untracked |
| `git_log` | 读 | 最近提交（hash、作者、日期、信息、改动统计） |
| `git_diff` | 读 | 工作区或已暂存改动；可限定路径、只看 stat；输出截断 |
| `git_commit` | 写 | 暂存并提交，返回 commit hash 与文件列表；无改动报错 |
| `git_push` | 写 | 推送到远端（对应发布页的推送能力） |
| prompt `git_commit_message` | — | 把当前改动喂给模型，让它起草提交信息 |

非目标（本次不做）：文章写入 / 创建工具、由服务端自动生成提交信息、前端设置页改动、OAuth。
（文章创建 / 保存工具已在 2026-12-22 的跟进中补上，见文末「跟进：文章创建与保存」。）

## 开源参照

- Capability：把 git 仓库操作以 MCP 工具暴露给 agent，并支持「起草提交信息 → 提交」。
- Sources：
  - [modelcontextprotocol/servers — mcp-server-git](https://github.com/modelcontextprotocol/servers/tree/main/src/git)
  - [modelcontextprotocol/go-sdk](https://github.com/modelcontextprotocol/go-sdk)
  - [Claude Code — MCP 文档](https://code.claude.com/docs/en/mcp)
- Borrow：工具命名（`git_status` / `git_log` / `git_commit` …）；固定仓库而非让调用方传 `repo_path`；
  工具失败用 `isError` 结果把错误文本回给模型；diff 固定 `--no-ext-diff --no-textconv`；
  `git_commit_message` prompt；参数不得注入 git 选项。
- Adapt：仓库写操作收进 `internal/git`（与现有 shell-out 封装同层），MCP 层只做参数与结果整形；
  提交做成「暂存 + 提交」一步，贴近「改完文章直接出 commit」的用法。
- Avoid：不复制 `repo_path` 参数、分支 / checkout / merge 等仓库级操作、提交者名字加后缀的做法。

## 任务清单

- [x] T1 需求落档（本文件）
- [x] T2 `go.mod`：引入 go-sdk v1.9.1，go 指令升到 1.25.0
- [x] T3 `internal/git`：新增 `CurrentBranch` / `Diff` / `CommitChanges`（含单元测试）
- [x] T4 `internal/mcpsrv`：服务端组装、7 个工具（初版）、`git_commit_message` prompt（含测试）
- [x] T5 `internal/httpapi`：挂载 `/api/mcp`，走现有鉴权守卫（含端到端测试）
- [x] T6 `README.md` + `README.zh-CN.md`：功能、技术栈、配置表补充 MCP
- [x] T7 `docs/MCP.md` 接入指南 + mkdocs 导航
- [x] T8 全量验证：`go vet`、`go test -race`、真实 MCP 客户端冒烟
- [x] T9 提交并开 PR（合并由人工执行）

## 执行中的调整

- 冒烟时发现一个真实的坑：`search_posts` / `read_post` 返回的 `path` 相对 content 目录
  （`post/hello/index.md`），而 `git_diff` / `git_commit` 的 `paths` 相对仓库根
  （`content/post/hello/index.md`）。把前者直接传进 `git_commit` 会报 pathspec 不匹配。
  已给两个文章工具的输出加 `git_path` 字段，并在 `git_commit` 遇到该错误时附上提示。
- `go.mod` 的 go 指令升到 1.25.0 后，go-sdk 的要求连带把 `golang.org/x/crypto`（0.40 → 0.48）
  等间接依赖升了小版本，全量测试验证无回归。
- hugo-admin 启动时会在站点仓库写 `.admin/settings.json` 与 `content/.admin/cache.db`；
  未在 `.gitignore` 忽略它们的仓库里，不传 `paths` 的 `git_commit` 会把它们一并提交
  （与发布页一致）。已在 `docs/MCP.md` 安全边界里提醒。

## 验证记录

### 自动化测试（2026-12-16）

| 检查 | 命令 | 结果 |
|---|---|---|
| 全量测试（与 CI `test.yml` 同命令） | `GOTOOLCHAIN=go1.26.12 go test -race -coverpkg=./internal/...,./cmd/... ./...` | 全部通过 |
| 最低 Go 版本构建与静态检查 | `GOTOOLCHAIN=go1.25.0 go build ./... && go vet ./...` | 通过 |
| 新增用例 | `internal/git` 12 个、`internal/mcpsrv` 10 个、`internal/httpapi` 3 个 MCP 用例 | 通过（含 -race） |
| 格式 | `gofmt -l internal/ cmd/` | 无输出 |
| pre-commit | `pre-commit run --files <改动文件>` | 全部通过 |
| 文档站 | `mkdocs build --strict` | 通过 |

### 真实二进制冒烟（2026-12-16）

用 `go build ./cmd/hugo-admin` 出来的真实二进制起临时实例（临时 HOME、临时端口、临时博客仓库，
不碰本机 `~/.hugo-admin` 和真实站点），用官方 SDK 写的 MCP 客户端（Claude Code 说的是同一套协议，
协商到 2026-07-28）走一遍：

1. 未带 token POST `/api/mcp` → 401
2. `initialize`：server=hugo-admin，version=3.2.0，protocol=2026-07-28
3. `tools/list`：7 个工具（初版）
4. `search_posts`（带 `path` 与 `git_path`）→ `read_post` → 改文章文件
5. `git_status` → `git_diff` → `git_log` → `git_commit`（hash 与 `git rev-parse HEAD` 一致）
6. `prompts/get git_commit_message` 返回带改动与最近提交的提示词
7. 仓库 `git log` 确认新提交落在临时仓库顶部

结论：SMOKE OK。

### 初版评审意见处理（PR #202，rs/review CONDITIONAL MERGE）

| 意见 | 级别 | 处理 |
|---|---|---|
| `search_posts` 的 `per_page` 只钳上界，负数会让 `posts.GetPosts` 切片越界 panic | should-fix | 改为 `min(max(perPage, 1), 50)`，测试补负数用例 |
| `headFiles` 按空白切 `diff-tree --name-status`，空格与中文路径解析错 | should-fix | 改用 `-z --no-renames` 按 NUL 解析；测试补中文目录与带空格文件名 |
| `git_push` 的 `remote`/`branch` 未校验，`--force` 会被当选项（强推） | should-fix | `Push` 校验远端名与分支名（拒绝 `-`/`+` 开头、`:`、`..`、空白等），参数前加 `--`；测试覆盖注入写法 |
| `writeMu` 只锁了 `CommitChanges`，发布路径 `AddAll`/`Commit`/`PublishSystem` 绕过 | should-fix | 发布路径纳入同一把锁（锁内 add+commit，推送在锁外）；测试验证并发提交成功与锁共享 |
| 带 `paths` 的 `git_commit` 提交失败时路径留在暂存区的副作用未写进文档 | nit | 写进 `docs/MCP.md` 行为说明与 `CommitChanges` 注释 |
| `DisableLocalhostProtection: true` 的说明 | nit | 评审确认理由成立，无需改动 |

### 未做

- 没有用 Claude Code CLI 本体实测（只用同协议的 SDK 客户端验证）；实测命令见 `docs/MCP.md`，接入后 `/mcp` 应显示 9 个工具（初版为 7 个）。
- 未部署、未合并 PR（合并由人工执行）。

## 跟进：文章创建与保存（2026-12-22）

需求原话（svtter）：

> 可以通过mcp创建新的文章吗
>
> 需要的。这个能力创建 pr 加上把。

| 编号 | 需求 | 出处 |
|---|---|---|
| R5 | MCP 支持新建文章与保存（修改）文章 | 「可以通过mcp创建新的文章吗」 |
| R6 | 补上该能力并开 PR | 「这个能力创建 pr 加上把」 |

新增工具：

| 工具 | 读写 | 说明 |
|---|---|---|
| `create_post` | 写 | 复用 `posts.CreatePost` 新建文章骨架（`content/post/<日期>-<slug>/index.md`），同名已存在时报错不覆盖；返回 `path` / `git_path` |
| `save_post` | 写 | 复用 `posts.SaveFile` 写入/更新文章：`path`、`content`、可选 `frontmatter` / `expected_mtime` / `force`；乐观锁冲突报错并提示先 `read_post` 或 `force=true`；返回 `path` / `git_path` / `mtime` |

设计要点：

- `read_post` 新增数值字段 `mtime`，与 `save_post` 返回的 `mtime` 一起供 `expected_mtime` 乐观锁使用（原 `modified_at` 只精确到秒）。
- `save_post` 标 `destructiveHint: true`（可能覆盖已有内容）；`create_post` 为纯新增，标 `false`。
- 复用 REST 既有语义与 `internal/posts` 实现；「同名文章不覆盖」下沉到 `posts.CreatePost`（`O_EXCL` 原子创建，REST 返回 409），标题用 YAML 编码，MCP 层拒绝空标题与含换行标题、错误文本去绝对路径，并补符号链接越界测试。
- `save_post` 在目标已有 frontmatter 而调用方未传 `frontmatter` 时报错，避免把 title/date/draft 等字段静默抹掉；传 `{}` 显式清空。
- `docs/MCP.md`、README（中英文）、CHANGELOG 同步更新。

任务清单：

- [x] F1 需求落档（本节）
- [x] F2 `internal/mcpsrv`：新增 `create_post` / `save_post`，`read_post` 补 `mtime`（含测试）
- [x] F3 `internal/httpapi`：端到端测试覆盖 create_post → save_post → git_commit，工具数更新为 9
- [x] F4 `docs/MCP.md`、README（中英文）、CHANGELOG 更新
- [x] F5 全量验证并开 PR（合并由人工执行）

### 跟进验证记录（2026-12-22）

| 检查 | 命令 | 结果 |
|---|---|---|
| 全量测试（与 CI `test.yml` 同命令） | `GOTOOLCHAIN=go1.26.12 go test -race -coverpkg=./internal/...,./cmd/... ./...` | 全部通过 |
| 最低 Go 版本构建与静态检查 | `GOTOOLCHAIN=go1.25.0 go build ./... && go vet ./...` | 通过 |
| 格式 | `gofmt -l internal/ cmd/` | 无输出 |
| pre-commit | `pre-commit run --files <改动文件>` | 全部通过 |
| 文档站 | `mkdocs build --strict -d /tmp/hugo-admin-mkdocs-write` | 通过 |

评审修复后复跑（2026-12-22）：上述全量测试、Go 1.25 构建与 vet、gofmt、pre-commit、mkdocs strict 再次全部通过。

真实二进制冒烟（2026-12-22，`/tmp/hugo-admin-mcp-smoke`，复用初版脚本并扩展）：

1. `tools/list`：9 个工具（含 `create_post`、`save_post`）
2. `create_post`（标题「冒烟新文章」）→ 返回 `post/2026-12-22-冒烟新文章/index.md` 与仓库相对 `git_path`
3. `save_post` 写入 frontmatter 与正文 → `read_post` 读回一致
4. 省略 `frontmatter` 保存已有文章 → isError「目标文章已有 frontmatter」；传过期 `expected_mtime` → isError「文件已被其他人修改」；`force=true` 覆盖成功
5. 改既有文章文件 → `git_status` / `git_diff` / `git_commit` 同时提交修改与新建文件（2 个文件，hash 与 `git rev-parse HEAD` 一致）
6. `git_commit_message` prompt 正常返回

结论：SMOKE OK。

### 跟进评审意见处理（PR #203，rs/review CONDITIONAL MERGE）

| 意见 | 级别 | 处理 |
|---|---|---|
| `save_post` 未传 `frontmatter` 时整文件覆盖，会把既有 frontmatter（含 `draft: true`）抹掉 | should-fix | 目标已有非空 frontmatter 且未传 `frontmatter` 时直接报错并指引传入 `read_post` 的 `frontmatter` 或 `frontmatter: {}` 显式清空；测试覆盖报错不改文件与 `{}` 清空 |
| `create_post` 防覆盖只在 MCP 层 `os.Stat` + `WriteFile`，非原子，且 REST 仍覆盖同名文章 | should-fix | 下沉到 `posts.CreatePost`：`os.OpenFile(..., O_CREATE\|O_EXCL)` 原子失败，导出 `ErrPostExists` 前缀；MCP 去掉自拼路径检查，HTTP 重复创建返回 409；`posts` 与 `httpapi` 各补测试 |
| 冲突错误回传 `CurrentMTime`，模型可立刻重试绕过乐观锁 | nit | 冲突错误不再给出当前 mtime，仅提示先 `read_post` 或向用户确认后 `force=true` |
| `CreatePost` 裸拼 YAML title，特殊字符生成非法 frontmatter | nit | 标题经 `yaml.Marshal` 编码，补 `A: B #c` 往返测试（posts 与 MCP 两层） |
| `TestCreatePostTool` 另取 `time.Now()` 跨午夜可能偶发失败 | nit | 改为断言前缀、长度与 slug 后缀，不写死日期 |
| `save_post`「返回新的 `path`」措辞误导 | nit | 文档与工具描述改为「返回 `path`、`git_path` 与 `mtime`」 |
| `docs/plan/mcp-support.md` 中 7 个工具未标「初版」 | nit | 两处补「（初版）」 |
