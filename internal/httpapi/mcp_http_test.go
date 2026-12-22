package httpapi

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/sun-praise/hugo-admin/v3/internal/git"
)

const mcpToken = "mcp-secret-token"

// newTempGitRepo 构造含一次初始提交的临时博客仓库（content/post/a.md）。
func newTempGitRepo(t *testing.T) string {
	t.Helper()
	t.Setenv("GIT_CONFIG_GLOBAL", "/dev/null")
	t.Setenv("GIT_CONFIG_SYSTEM", "/dev/null")
	repo := t.TempDir()
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	write := func(rel, content string) {
		t.Helper()
		path := filepath.Join(repo, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	run("init", "-b", "main")
	run("config", "user.name", "测试")
	run("config", "user.email", "test@test.local")
	write("content/post/a.md", "---\ntitle: A\n---\na\n")
	run("add", "-A")
	run("commit", "-m", "init")
	return repo
}

// newMCPTestServer 起一个带 git 仓库、启用了机器 token 的测试服务。
func newMCPTestServer(t *testing.T) (*httptest.Server, string) {
	t.Helper()
	repo := newTempGitRepo(t)
	svc, err := git.New(repo, nil)
	if err != nil {
		t.Fatal(err)
	}
	ts := newTestServerOpts(t, filepath.Join(repo, "content"), Options{Git: svc, APIToken: mcpToken})
	return ts, repo
}

// postMCPInitialize 以给定 Authorization 头 POST 一条 initialize，返回状态码与响应体。
func postMCPInitialize(t *testing.T, client *http.Client, url, authorization string) (int, string) {
	t.Helper()
	body := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"t","version":"0"}}}`
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, url, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("MCP-Protocol-Version", "2025-06-18")
	if authorization != "" {
		req.Header.Set("Authorization", authorization)
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(data)
}

// MCP 端点在 /api/ 前缀下，必须受全局守卫保护：外部 agent 只能凭机器
// token（或浏览器会话）进入。
func TestMCPGuard(t *testing.T) {
	ts, _ := newMCPTestServer(t)
	client := &http.Client{} // 不带 cookie jar，排除会话干扰
	endpoint := ts.URL + "/api/mcp"

	status, body := postMCPInitialize(t, client, endpoint, "")
	if status != http.StatusUnauthorized || !strings.Contains(body, "未登录或会话已过期") {
		t.Fatalf("无凭据 = %d %s", status, body)
	}
	if status, _ := postMCPInitialize(t, client, endpoint, "Bearer wrong-token"); status != http.StatusUnauthorized {
		t.Fatalf("错误 token = %d，应 401", status)
	}
	status, body = postMCPInitialize(t, client, endpoint, "Bearer "+mcpToken)
	if status != http.StatusOK || !strings.Contains(body, `"name":"hugo-admin"`) {
		t.Fatalf("正确 token = %d %s", status, body)
	}

	// token 未配置时 Bearer 通道关闭（与 /api/* 其余端点一致）
	noToken := newTestServerOpts(t, "", Options{})
	if status, _ := postMCPInitialize(t, client, noToken.URL+"/api/mcp", "Bearer anything"); status != http.StatusUnauthorized {
		t.Fatalf("token 未配置 = %d，应 401", status)
	}

	// 无状态模式不提供独立 SSE 流；鉴权通过后由 SDK 回 405
	req, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, endpoint, nil)
	req.Header.Set("Authorization", "Bearer "+mcpToken)
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("GET = %d，应 405", resp.StatusCode)
	}

	// 只认精确路径：带尾斜杠落到 SPA 兜底的 JSON 404
	if status, _ := postMCPInitialize(t, client, endpoint+"/", "Bearer "+mcpToken); status != http.StatusNotFound {
		t.Fatalf("/api/mcp/ = %d，应 404", status)
	}
}

type bearerTransport struct {
	http.RoundTripper
	token string
}

func (tr bearerTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	req.Header.Set("Authorization", "Bearer "+tr.token)
	return tr.RoundTripper.RoundTrip(req)
}

func connectMCP(t *testing.T, ts *httptest.Server, client *http.Client) *mcp.ClientSession {
	t.Helper()
	clientSession, err := mcp.NewClient(&mcp.Implementation{Name: "test-agent", Version: "0"}, nil).Connect(
		t.Context(), &mcp.StreamableClientTransport{Endpoint: ts.URL + "/api/mcp", HTTPClient: client}, nil)
	if err != nil {
		t.Fatalf("MCP connect: %v", err)
	}
	t.Cleanup(func() { clientSession.Close() })
	return clientSession
}

// structured 把工具结果的结构化内容解成 map，断言不是错误结果。
func structured(t *testing.T, name string, res *mcp.CallToolResult, err error) map[string]any {
	t.Helper()
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	if res.IsError {
		t.Fatalf("%s: isError: %v", name, res.Content)
	}
	if res.StructuredContent == nil {
		t.Fatalf("%s: 没有 structuredContent", name)
	}
	data, _ := json.Marshal(res.StructuredContent)
	var out map[string]any
	if err := json.Unmarshal(data, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

// 外部 agent（如 Claude Code）的真实接法：Bearer token 过守卫，再走完整
// MCP 流程，git_commit 确实在站点仓库里产生提交。
func TestMCPEndToEndBearer(t *testing.T) {
	ts, repo := newMCPTestServer(t)
	cs := connectMCP(t, ts, &http.Client{Transport: bearerTransport{http.DefaultTransport, mcpToken}})

	tools, err := cs.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(tools.Tools) != 9 {
		t.Fatalf("tools = %d: %v", len(tools.Tools), tools.Tools)
	}

	searchRes, err := cs.CallTool(t.Context(), &mcp.CallToolParams{Name: "search_posts"})
	search := structured(t, "search_posts", searchRes, err)
	posts, _ := search["posts"].([]any)
	if search["total"] != float64(1) || len(posts) != 1 {
		t.Fatalf("search_posts = %v", search)
	}
	if post, _ := posts[0].(map[string]any); post["path"] != "post/a.md" || post["title"] != "A" {
		t.Fatalf("post = %v", posts[0])
	}

	readRes, err := cs.CallTool(t.Context(), &mcp.CallToolParams{
		Name: "read_post", Arguments: map[string]any{"path": "post/a.md"},
	})
	read := structured(t, "read_post", readRes, err)
	if read["content"] != "a\n" {
		t.Fatalf("read_post = %v", read)
	}

	// 新建文章 → 写入正文与 frontmatter → 后续与既有改动一起提交
	createRes, err := cs.CallTool(t.Context(), &mcp.CallToolParams{
		Name: "create_post", Arguments: map[string]any{"title": "E2E 新文章"},
	})
	created := structured(t, "create_post", createRes, err)
	newPath, _ := created["path"].(string)
	newGitPath := "content/" + newPath
	if newPath == "" || !strings.HasPrefix(newPath, "post/") {
		t.Fatalf("create_post = %v", created)
	}
	saveRes, err := cs.CallTool(t.Context(), &mcp.CallToolParams{
		Name: "save_post", Arguments: map[string]any{
			"path":        newPath,
			"frontmatter": map[string]any{"title": "E2E 新文章", "draft": true},
			"content":     "e2e body\n",
		},
	})
	saved := structured(t, "save_post", saveRes, err)
	if saved["path"] != newPath || saved["mtime"] == nil {
		t.Fatalf("save_post = %v", saved)
	}
	readBackRes, err := cs.CallTool(t.Context(), &mcp.CallToolParams{
		Name: "read_post", Arguments: map[string]any{"path": newPath},
	})
	readBack := structured(t, "read_post", readBackRes, err)
	if readBack["content"] != "e2e body" {
		t.Fatalf("新建文章内容 = %v", readBack)
	}

	// 改完文章后直接出 commit：这正是 MCP 提交能力要覆盖的场景
	if err := os.WriteFile(filepath.Join(repo, "content/post/a.md"), []byte("---\ntitle: A\n---\na changed\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	stRes, err := cs.CallTool(t.Context(), &mcp.CallToolParams{Name: "git_status"})
	st := structured(t, "git_status", stRes, err)
	if st["branch"] != "main" || st["has_changes"] != true {
		t.Fatalf("git_status = %v", st)
	}
	commitRes, err := cs.CallTool(t.Context(), &mcp.CallToolParams{
		Name: "git_commit", Arguments: map[string]any{
			"message": "content: 修改 a 并新增文章", "paths": []any{"content/post/a.md", newGitPath},
		},
	})
	commit := structured(t, "git_commit", commitRes, err)
	if files, _ := commit["files"].([]any); len(files) != 2 {
		t.Fatalf("git_commit files = %v", commit["files"])
	}
	head, err := exec.Command("git", "-C", repo, "rev-parse", "HEAD").Output()
	if err != nil {
		t.Fatal(err)
	}
	hash, _ := commit["hash"].(string)
	if hash == "" || string(head) != hash+"\n" {
		t.Fatalf("hash = %v，HEAD = %s", commit["hash"], head)
	}
	subject, _ := exec.Command("git", "-C", repo, "log", "-1", "--format=%s").Output()
	if string(subject) != "content: 修改 a 并新增文章\n" {
		t.Fatalf("提交信息 = %q", subject)
	}

	// 会话外的未登录请求仍然被挡在外面
	if status, _ := postMCPInitialize(t, &http.Client{}, ts.URL+"/api/mcp", ""); status != http.StatusUnauthorized {
		t.Fatalf("无凭据 = %d，应 401", status)
	}
}

// 浏览器登录态同样可以访问 MCP 端点（守卫对会话 cookie 与 Bearer 一视同仁）。
func TestMCPEndToEndSession(t *testing.T) {
	ts, _ := newMCPTestServer(t)
	client := ts.Client() // 自带 cookie jar
	login(t, client, ts.URL)
	cs := connectMCP(t, ts, client)

	tools, err := cs.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(tools.Tools) != 9 {
		t.Fatalf("tools = %d", len(tools.Tools))
	}
}
