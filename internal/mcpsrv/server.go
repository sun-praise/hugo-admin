// Package mcpsrv 把 hugo-admin 的文章与 git 能力以 MCP（Model Context
// Protocol）服务端的形式暴露给 Claude Code 这类外部 agent。
//
// 传输用 Streamable HTTP 的无状态模式：每个请求独立处理，服务重启后客户端
// 不必重新握手，长驻进程也不会积压会话。鉴权不在本包——端点挂在 /api/mcp，
// 由 httpapi 的全局守卫（Bearer token 或会话 cookie）放行。
package mcpsrv

import (
	"context"
	"fmt"
	"log"
	"log/slog"
	"net/http"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/sun-praise/hugo-admin/v3/internal/git"
)

// instructions 随 initialize 下发给客户端，是对模型的使用说明。
const instructions = "hugo-admin 管理一个 Hugo 博客站点，工具分两类：\n" +
	"1. 文章（search_posts / read_post / create_post / save_post）：path 相对 content 目录（如 post/hello/index.md），先 search_posts 找到路径再 read_post；新建文章用 create_post，写正文与 frontmatter 用 save_post（已有 frontmatter 的文章要带上 frontmatter，覆盖已有内容时带 expected_mtime 做乐观锁，确认要覆盖才传 force=true）。\n" +
	"2. git（git_*）：操作的是博客站点仓库，不是 hugo-admin 自身的代码。\n" +
	"提交流程：git_status 看改动 → git_diff 看内容 → git_log 参考既有提交信息风格 → git_commit 提交。\n" +
	"git_commit 只提交不推送；git_push 会推送到远端并通常触发站点部署，属于发布动作，调用前先确认用户确实要发布。"

// Deps 是工具的后端依赖。Git 为 nil 时 git_* 工具与 git_commit_message
// 一律返回「git 服务不可用」。RepoRoot 是站点仓库根（HUGO_ROOT），用来把
// 相对 content 目录的文章路径换算成 git_* 工具要的仓库相对路径。
type Deps struct {
	ContentDir string
	RepoRoot   string
	Git        *git.Service
	// AllowedCategories 返回分类白名单；nil 或返回空切片表示不限制。
	AllowedCategories func() []string
}

// Server 是注册好工具与 prompt 的 MCP 服务端，可直接作为 http.Handler 挂载。
type Server struct {
	deps    Deps
	srv     *mcp.Server
	handler http.Handler
}

// New 创建服务端并注册全部工具与 prompt。name 与 version 进入 initialize
// 结果的 serverInfo。
func New(name, version string, deps Deps) *Server {
	s := &Server{deps: deps}
	s.srv = mcp.NewServer(
		&mcp.Implementation{Name: name, Title: "Hugo Admin", Version: version},
		&mcp.ServerOptions{Instructions: instructions},
	)
	s.registerTools()
	s.srv.AddPrompt(&mcp.Prompt{
		Name:        "git_commit_message",
		Title:       "起草提交信息",
		Description: "把博客仓库当前的改动与最近提交交给模型，让它起草一条提交信息",
	}, s.gitCommitMessagePrompt)
	s.handler = mcp.NewStreamableHTTPHandler(
		func(*http.Request) *mcp.Server { return s.srv },
		&mcp.StreamableHTTPOptions{
			Stateless: true,
			// SDK 默认拒绝「经回环地址到达、Host 头却不是 localhost」的请求，
			// 用来给不带鉴权的本地 MCP server 挡 DNS 重绑定。本端点有鉴权
			// 守卫（跨站请求带不上 Bearer token，也带不上会话 cookie），而同机
			// 反向代理（如 nginx → 127.0.0.1:5050）的 Host 头必然不是
			// localhost，开着会把它误伤，故关闭。
			DisableLocalhostProtection: true,
			Logger:                     slog.New(logBridge{}),
		},
	)
	return s
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.handler.ServeHTTP(w, r)
}

// registerTools 注册全部工具。只读工具标 ReadOnlyHint；写工具不标只读，
// 其中可能覆盖既有内容的（save_post）标 destructive，提交与推送是追加式
// 操作不标 destructive，推送另标「与外部世界交互」。
func (s *Server) registerTools() {
	mcp.AddTool(s.srv, readOnlyTool(
		"search_posts", "搜索文章",
		"按关键词、标签或分类搜索博客文章（Hugo content 目录下的 Markdown）。query 为空时按日期列出全部文章。返回的 path 相对 content 目录，可直接传给 read_post；git_path 相对仓库根，是 git_diff / git_commit 的 paths 要的形式。",
	), s.searchPosts)
	mcp.AddTool(s.srv, readOnlyTool(
		"read_post", "读取文章",
		"读取一篇文章的 frontmatter 与正文。path 为相对 content 目录的路径（如 post/hello/index.md），可从 search_posts 的结果获得；返回里的 git_path 是它相对仓库根的写法，可直接放进 git_commit 的 paths，mtime 可传给 save_post 做乐观锁。",
	), s.readPost)
	mcp.AddTool(s.srv, writeTool(
		"create_post", "创建文章",
		"在 content/post 下新建一篇文章骨架（index.md：标题、当日日期、draft: true、空的 tags/categories 与占位正文），返回 path（相对 content 目录）与 git_path（相对仓库根）。同日同名文章已存在时报错而不覆盖；写正文用 save_post，改完可用 git_status / git_commit 提交。",
		false, false, false,
	), s.createPost)
	mcp.AddTool(s.srv, writeTool(
		"save_post", "保存文章",
		"写入或更新一篇文章：path 相对 content 目录（如 post/hello/index.md），content 是 frontmatter 之外的正文；frontmatter 提供时整体替换 frontmatter 块。目标文章已有 frontmatter 时必须显式传 frontmatter（用 read_post 返回的那份），传空对象 {} 才清空 frontmatter；新文件或原本没有 frontmatter 的文件不传则把 content 原样写入。覆盖已有内容时建议带 expected_mtime（read_post / save_post 返回的 mtime）做乐观锁：文件已被改动会报错而不覆盖，确认要覆盖可传 force=true。返回 path、git_path 与 mtime。",
		true, false, false,
	), s.savePost)
	mcp.AddTool(s.srv, readOnlyTool(
		"git_status", "查看仓库状态",
		"查看博客仓库当前的分支与改动：已暂存、未暂存、未跟踪的文件。",
	), s.gitStatus)
	mcp.AddTool(s.srv, readOnlyTool(
		"git_log", "查看提交历史",
		"查看博客仓库最近的提交记录（hash、作者、日期、提交信息、改动统计），可用于参照既有提交信息的风格。",
	), s.gitLog)
	mcp.AddTool(s.srv, readOnlyTool(
		"git_diff", "查看改动内容",
		"查看博客仓库的改动内容。默认是未暂存的改动；staged=true 看已暂存改动；stat_only=true 只返回文件级摘要；paths 限定路径（相对仓库根，即 search_posts 返回的 git_path）。输出过长会被截断。",
	), s.gitDiff)
	mcp.AddTool(s.srv, writeTool(
		"git_commit", "提交改动",
		"暂存并提交博客仓库的改动，返回新提交的 hash 与文件列表。不会推送到远端。paths 留空时提交全部改动；给定 paths 时只提交这些路径（相对仓库根，如 content/post/hello/index.md，即 search_posts / read_post 返回的 git_path）。没有可提交的改动时会报错。",
		false, false, false,
	), s.gitCommit)
	mcp.AddTool(s.srv, writeTool(
		"git_push", "推送到远端",
		"把博客仓库的提交推送到远端。推送后通常会触发站点构建部署，调用前应确认用户确实要发布。remote 默认 origin，branch 默认当前分支。",
		false, true, true,
	), s.gitPush)
}

// readOnlyTool 构造只读工具：不改动环境，也不与外部世界交互。
func readOnlyTool(name, title, desc string) *mcp.Tool {
	return &mcp.Tool{
		Name: name, Title: title, Description: desc,
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: boolPtr(false)},
	}
}

// writeTool 构造写工具。destructive 表示可能覆盖或修改既有内容（如 save_post
// 重写已有文章）；追加式操作（提交、推送）为 false。idempotent 表示同样参数
// 重复调用是否无副作用，openWorld 表示是否与外部世界（远端）交互。
func writeTool(name, title, desc string, destructive, idempotent, openWorld bool) *mcp.Tool {
	return &mcp.Tool{
		Name: name, Title: title, Description: desc,
		Annotations: &mcp.ToolAnnotations{
			DestructiveHint: boolPtr(destructive),
			IdempotentHint:  idempotent,
			OpenWorldHint:   boolPtr(openWorld),
		},
	}
}

func boolPtr(b bool) *bool { return &b }

// logBridge 把 SDK 的告警与错误接到标准 log，与服务其余日志同一出口。
// Info 级是会话生命周期流水，不记录，避免刷屏。
type logBridge struct{}

func (logBridge) Enabled(_ context.Context, level slog.Level) bool { return level >= slog.LevelWarn }

func (logBridge) Handle(_ context.Context, r slog.Record) error {
	var b strings.Builder
	fmt.Fprintf(&b, "mcp: %s: %s", r.Level, r.Message)
	// SDK 有的日志把错误放在属性里（如 "error", err），一并带出来
	r.Attrs(func(a slog.Attr) bool {
		fmt.Fprintf(&b, " %s=%v", a.Key, a.Value.Any())
		return true
	})
	log.Print(b.String())
	return nil
}

func (logBridge) WithAttrs([]slog.Attr) slog.Handler { return logBridge{} }

func (logBridge) WithGroup(string) slog.Handler { return logBridge{} }
