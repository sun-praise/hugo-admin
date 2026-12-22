package httpapi

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sun-praise/hugo-admin/v3/internal/git"
)

// newGitTestServer 用 seedGitRepo 的仓库起服务：
// 初始 d.md 已暂存、b.md 已修改（未暂存）、c.md 未跟踪。
func newGitTestServer(t *testing.T) *httptest.Server {
	t.Helper()
	repo := seedGitRepo(t)
	svc, err := git.New(repo, nil)
	if err != nil {
		t.Fatalf("git service: %v", err)
	}
	return newTestServerFull(t, filepath.Join(repo, "content"), svc, nil)
}

func gitStatusOf(t *testing.T, client *http.Client, base string) map[string]any {
	t.Helper()
	status, body := doJSON(t, client, "GET", base+"/api/git/status", nil)
	if status != 200 || body["success"] != true {
		t.Fatalf("git status: %d %v", status, body)
	}
	return body
}

// gitIndexPaths 取 status 响应里的某个路径列表（JSON 数组 → []string）。
func gitIndexPaths(v any) []string {
	items, _ := v.([]any)
	out := make([]string, 0, len(items))
	for _, it := range items {
		s, _ := it.(string)
		out = append(out, s)
	}
	return out
}

func gitHasPath(paths []string, want string) bool {
	for _, p := range paths {
		if p == want {
			return true
		}
	}
	return false
}

func TestGitStageCommitUnstage(t *testing.T) {
	ts := newGitTestServer(t)
	client := ts.Client()
	login(t, client, ts.URL)

	// 只暂存未跟踪的 c.md，d.md 保持已暂存
	status, body := doJSON(t, client, "POST", ts.URL+"/api/git/stage",
		map[string]any{"files": []string{"content/post/c.md"}})
	if status != 200 || body["success"] != true {
		t.Fatalf("stage: %d %v", status, body)
	}
	staged := gitIndexPaths(gitStatusOf(t, client, ts.URL)["staged"])
	if len(staged) != 2 || !gitHasPath(staged, "content/post/d.md") || !gitHasPath(staged, "content/post/c.md") {
		t.Fatalf("staged = %v", staged)
	}

	// 把 d.md 移出暂存区：只剩 c.md
	status, body = doJSON(t, client, "POST", ts.URL+"/api/git/unstage",
		map[string]any{"files": []string{"content/post/d.md"}})
	if status != 200 || body["success"] != true {
		t.Fatalf("unstage: %d %v", status, body)
	}
	if staged = gitIndexPaths(gitStatusOf(t, client, ts.URL)["staged"]); len(staged) != 1 || staged[0] != "content/post/c.md" {
		t.Fatalf("staged after unstage = %v", staged)
	}

	// 提交：只含 c.md，b.md 的修改仍留在工作区
	status, body = doJSON(t, client, "POST", ts.URL+"/api/git/commit",
		map[string]any{"message": "feat: 新文章 c"})
	if status != 200 || body["success"] != true {
		t.Fatalf("commit: %d %v", status, body)
	}
	hash, _ := body["hash"].(string)
	if len(hash) != 40 {
		t.Fatalf("hash = %q", hash)
	}
	st := gitStatusOf(t, client, ts.URL)
	if len(gitIndexPaths(st["staged"])) != 0 {
		t.Fatalf("staged after commit = %v", st["staged"])
	}
	if !gitHasPath(gitIndexPaths(st["unstaged"]), "content/post/b.md") {
		t.Fatalf("b.md 应仍未提交: %v", st["unstaged"])
	}

	// 提交记录最新一条即本次提交
	status, body = doJSON(t, client, "GET", ts.URL+"/api/git/commits?count=1", nil)
	commits, _ := body["commits"].([]any)
	if len(commits) != 1 {
		t.Fatalf("commits = %v", body)
	}
	first, _ := commits[0].(map[string]any)
	if first["hash"] != hash || first["message"] != "feat: 新文章 c" {
		t.Fatalf("latest commit = %v", first)
	}

	// 暂存区为空 → 400，提示先暂存
	status, body = doJSON(t, client, "POST", ts.URL+"/api/git/commit", map[string]any{"message": "x"})
	if status != 400 || body["success"] != false || body["hash"] != "" ||
		!strings.Contains(body["message"].(string), "暂存区为空") {
		t.Fatalf("empty commit: %d %v", status, body)
	}

	// 全部暂存 → 全部取消暂存：工作区改动保留
	status, body = doJSON(t, client, "POST", ts.URL+"/api/git/stage", map[string]any{"all": true})
	if status != 200 || body["success"] != true {
		t.Fatalf("stage all: %d %v", status, body)
	}
	staged = gitIndexPaths(gitStatusOf(t, client, ts.URL)["staged"])
	if !gitHasPath(staged, "content/post/b.md") || !gitHasPath(staged, "content/post/d.md") {
		t.Fatalf("staged all = %v", staged)
	}
	status, body = doJSON(t, client, "POST", ts.URL+"/api/git/unstage", map[string]any{"all": true})
	if status != 200 || body["success"] != true {
		t.Fatalf("unstage all: %d %v", status, body)
	}
	st = gitStatusOf(t, client, ts.URL)
	if len(gitIndexPaths(st["staged"])) != 0 || st["has_changes"] != true {
		t.Fatalf("after unstage all = %v", st)
	}

	// 参数校验：既没有 all 也没有 files
	for _, path := range []string{"/api/git/stage", "/api/git/unstage"} {
		status, body = doJSON(t, client, "POST", ts.URL+path, map[string]any{})
		if status != 400 || body["message"] != "缺少要操作的文件" {
			t.Fatalf("%s 空请求: %d %v", path, status, body)
		}
	}

	// 仓库外路径由 git 拒绝
	status, body = doJSON(t, client, "POST", ts.URL+"/api/git/stage",
		map[string]any{"files": []string{"../../outside.md"}})
	if status != 400 || body["success"] != false {
		t.Fatalf("outside path: %d %v", status, body)
	}
}

func TestGitIndexNotRepo(t *testing.T) {
	// HugoRoot 存在但不是 git 仓库：stage / unstage 走 400 的业务错误，而不是 500
	svc, err := git.New(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	ts := newTestServerFull(t, "", svc, nil)
	client := ts.Client()
	login(t, client, ts.URL)
	for _, path := range []string{"/api/git/stage", "/api/git/unstage"} {
		status, body := doJSON(t, client, "POST", ts.URL+path, map[string]any{"all": true})
		if status != 400 || body["success"] != false || body["message"] != "当前目录不是有效的 git 仓库" {
			t.Fatalf("%s 非仓库: %d %v", path, status, body)
		}
	}
}

func TestGitCommitRequiresLogin(t *testing.T) {
	ts := newGitTestServer(t)
	for _, path := range []string{"/api/git/stage", "/api/git/unstage", "/api/git/commit"} {
		status, body := doJSON(t, &http.Client{}, "POST", ts.URL+path, map[string]any{"all": true})
		if status != 401 {
			t.Fatalf("%s 未登录 status = %d %v", path, status, body)
		}
	}
}
