# MCP 接入（Claude Code 等 agent）

hugo-admin 内置一个 MCP（Model Context Protocol）服务端，把文章与 git 能力开放给
Claude Code 这类外部 agent。你可以直接在终端或编辑器里让 agent 搜文章、读文章、
看改动、写提交信息并提交，不必切到管理后台。

| 项 | 值 |
|---|---|
| 端点 | `POST /api/mcp`（Streamable HTTP，无状态） |
| 鉴权 | 与管理 API 同一套：`Authorization: Bearer <API token>`，或浏览器登录态 |
| 实现 | 官方 Go SDK [`modelcontextprotocol/go-sdk`](https://github.com/modelcontextprotocol/go-sdk) |

## 前置配置：准备 token

机器鉴权 token 的来源与 [Agent 导入 API](development/agent-import-api.md) 相同，**设置页优先**：

1. 管理界面 → 设置 → 常规设置 → 「API 访问」→ 生成 Token。明文只展示一次。
2. 或启动时配置环境变量 `API_TOKEN`（也可写进 `.env`）。

两者都未配置时，端点只接受浏览器会话，外部 agent 会收到 401。

## 接入 Claude Code

```bash
claude mcp add --transport http hugo-admin http://127.0.0.1:5050/api/mcp \
  --header "Authorization: Bearer <你的 token>"
```

- 地址按实际部署填：同机是 `http://127.0.0.1:<PORT>/api/mcp`，走反向代理就用对外域名（如 `https://admin.example.com/api/mcp`）。路径必须精确到 `/api/mcp`，带尾斜杠会 404。
- 默认只对当前项目生效；想在本机所有项目里都能用，加 `--scope user`。
- 接入后在 Claude Code 里输入 `/mcp`，应看到 `hugo-admin` 已连接、7 个工具可用。

命令行里的明文 token 会留在 shell 历史中。介意的话改用项目根的 `.mcp.json`，用环境变量占位（Claude Code 支持在 `.mcp.json` 里展开 `${VAR}`），token 本身放在 shell 环境里：

```json
{
  "mcpServers": {
    "hugo-admin": {
      "type": "http",
      "url": "http://127.0.0.1:5050/api/mcp",
      "headers": { "Authorization": "Bearer ${HUGO_ADMIN_TOKEN}" }
    }
  }
}
```

项目级 `.mcp.json` 里的服务器首次使用时要在 Claude Code 中批准；`HUGO_ADMIN_TOKEN` 没设置的话请求头会变成空的 `Bearer `，表现为 401。

其他支持 Streamable HTTP 的客户端（Cursor、Codex 等）配置方式类似：传输类型选 HTTP / streamable，URL 填端点，请求头带上 `Authorization: Bearer <token>`。客户端自带的连接测试如果直接发不带 token 的请求，会得到 401，属于预期。

## 工具

| 工具 | 读 / 写 | 作用 |
|---|---|---|
| `search_posts` | 读 | 按关键词、标签、分类搜索文章；`query` 为空时按日期列出全部。返回的 `path` 相对 content 目录，`git_path` 相对仓库根 |
| `read_post` | 读 | 读取文章的 frontmatter 与正文；只接受 content 目录内的文本文件，返回里带 `git_path` |
| `git_status` | 读 | 当前分支与改动：已暂存、未暂存、未跟踪 |
| `git_log` | 读 | 最近提交（hash、作者、日期、提交信息、改动统计），用来参照既有的提交信息风格 |
| `git_diff` | 读 | 改动内容。默认看未暂存改动；`staged`、`stat_only`、`paths` 可选（`paths` 相对仓库根，即 `git_path`）。超过 2 万字符会截断 |
| `git_commit` | 写 | 暂存并提交，返回新提交的 hash 与文件列表。`paths` 留空提交全部改动，给定则只提交这些路径（`git_path`）。**不推送** |
| `git_push` | 写 | 推送到远端（`remote` 默认 `origin`，`branch` 默认当前分支；只接受普通分支名，带选项或 refspec 写法会被拒）。通常会触发站点构建部署 |
| `git_commit_message`（prompt） | — | 把当前改动与最近提交交给模型起草提交信息。Claude Code 里对应 `/mcp__hugo-admin__git_commit_message` |

只读工具在协议里标了 `readOnlyHint`，写工具没有；客户端可据此区分「查看」和「改动」，配置不同的确认策略。

## 典型用法

改完文章（在管理后台或直接改文件都行），在 Claude Code 里说：

> 用 hugo-admin 看一下当前改动，按仓库以往的提交信息风格写一条提交信息并提交，不要推送。

agent 会依次调用 `git_status` → `git_diff` →（参考 `git_log`）→ `git_commit`，并回报新提交的 hash。
确认无误后再说「推送」，它才会调用 `git_push`。

`git_commit` 的两种范围：

- 不传 `paths`：暂存并提交全部改动，等价于发布页的「添加全部 → 提交」那一步。
- 传 `paths`（如 `["content/post/hello/index.md"]`）：只提交这些路径，其他已暂存的改动原样留在暂存区。

## 行为说明

- **仓库是固定的。** git 工具操作的是 `HUGO_ROOT` 指向的站点仓库，调用方不能指定别的仓库或路径外的位置。
- **两种路径写法。** 文章工具的 `path` 相对 content 目录（`post/hello/index.md`），git 工具（`git_diff` / `git_commit`）的 `paths` 相对仓库根（`content/post/hello/index.md`）。`search_posts` 与 `read_post` 都会返回 `git_path`（即仓库相对写法），直接用它即可；把 `path` 误传给 `git_commit` 时，报错里会提示改用 `git_path`。
- **路径只收字面量。** `git_commit` / `git_diff` 的 `paths` 必须是仓库内的相对路径；越界（`..`）、`.git/` 内部、以 `-` 或 `:` 开头、含 `* ? [` 的路径都会被拒绝，不会传给 git。
- **参数校验是严格的。** 传了工具没有的字段、或缺少必填字段（`read_post` 的 `path`、`git_commit` 的 `message`），请求在校验阶段就被拒。
- **带 `paths` 的 `git_commit` 失败时路径会留在暂存区。** 提交前先把这些路径加入暂存区，若提交本身失败（例如仓库的 `pre-commit` 钩子不通过），不会自动回滚——重试或清理前先用 `git_status` 看一眼。
- **diff 是 git 自己的输出。** 固定带 `--no-ext-diff --no-textconv`，不会执行仓库里配置的外部 diff 或文本转换程序。
- **无状态。** 每个请求独立处理，hugo-admin 重启后客户端不需要重新握手。
- **未跟踪文件同时列在「未暂存」和「未跟踪」里**，与 `/api/git/status` 及发布页的口径一致；未跟踪文件的内容不出现在 `git_diff` 里。

## 安全边界

- token 等同于管理员对机器接口的权限：能读文章，也能提交、推送。请按管理员密码对待，不要提交进仓库或贴到聊天里；怀疑泄露时在设置页重新生成，旧 token 立即失效。
- `git_commit` 只在本地产生提交，不触碰远端；`git_push` 才会推送并触发部署。让 agent「提交」不会意外发布。
- 非本机访问请走 HTTPS：token 会随每个请求发送。
- hugo-admin 运行时会在站点仓库下写 `.admin/settings.json`（设置，含 `security` 区块）与 `content/.admin/cache.db`（缓存）。请确认站点仓库的 `.gitignore` 已忽略 `**/.admin/` 与 `*.db`——否则不传 `paths` 的 `git_commit`（以及后台的「发布」）会把它们一并提交进历史。
- 提交沿用仓库自身的 git 配置：作者身份取自 `user.name` / `user.email`（仓库或全局配置），`pre-commit` 等钩子照常执行；身份缺失或钩子失败时，错误原文会返回给 agent。

## 故障排查

| 现象 | 原因与处理 |
|---|---|
| 客户端提示未授权 / 401 | 没带 token、token 不对，或 hugo-admin 侧根本没配置 token。在设置页「API 访问」生成或重新生成，并更新客户端配置 |
| 连接失败 / 404 | 核对地址：协议、主机、端口要与管理后台一致，路径必须是 `/api/mcp`（无尾斜杠） |
| `GET /api/mcp` 返回 405 | 正常。端点是无状态模式，只接 `POST`；支持 MCP 的客户端不会因此失败 |
| 工具报「没有需要提交的改动」 | 工作区确实是干净的，可用 `git_log` 确认最近一次提交 |
| 工具报「路径不合法」 | `paths` 用仓库内的字面相对路径，不要用 `..`、通配符或绝对路径 |
| `git_commit` 报 `pathspec ... did not match any files` | 把相对 content 目录的 `path` 当成仓库相对路径传了。用 `search_posts` / `read_post` 返回的 `git_path`（`content/...` 开头） |

`claude mcp list` 可查看连接状态；hugo-admin 的日志里以 `mcp:` 开头的是 SDK 侧的告警与错误。
