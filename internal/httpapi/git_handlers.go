package httpapi

import (
	"net/http"

	"github.com/sun-praise/hugo-admin/v3/internal/git"
)

// 对齐 routes/publish_routes.py 的 git 端点。
// /api/git/pushes 依赖推送历史数据库，待 sqlite 批次迁移。

// gitOrUnavailable 统一 nil 保护（仅测试环境会出现未注入）。
func (s *Server) gitOrUnavailable(w http.ResponseWriter) *git.Service {
	if s.gitSvc == nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{
			"success": false, "message": "Git 服务未初始化",
		})
		return nil
	}
	return s.gitSvc
}

// GET /api/git/pushes?page=&per_page=
// 对齐 publish_routes.git_pushes：分页查询推送历史。
func (s *Server) handleGitPushes(w http.ResponseWriter, r *http.Request) {
	if s.database == nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{
			"success": false, "message": "推送历史不可用：数据库未初始化",
		})
		return
	}
	page := intParam(r, "page", 1)
	perPage := intParam(r, "per_page", 20)
	if page < 1 {
		page = 1
	}
	if perPage < 1 {
		perPage = 20
	}
	if perPage > 100 {
		perPage = 100
	}

	pushes, total, err := s.database.ListPushes(perPage, (page-1)*perPage)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{
			"success": false, "message": "获取推送历史失败: " + err.Error(),
		})
		return
	}
	totalPages := 1
	if perPage > 0 {
		totalPages = (total + perPage - 1) / perPage
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"success":     true,
		"pushes":      pushes,
		"total":       total,
		"page":        page,
		"per_page":    perPage,
		"total_pages": totalPages,
	})
}

// GET /api/git/status
func (s *Server) handleGitStatus(w http.ResponseWriter, r *http.Request) {
	if svc := s.gitOrUnavailable(w); svc != nil {
		writeJSON(w, http.StatusOK, svc.GetStatus())
	}
}

// GET /api/git/commits?count=
func (s *Server) handleGitCommits(w http.ResponseWriter, r *http.Request) {
	if svc := s.gitOrUnavailable(w); svc != nil {
		writeJSON(w, http.StatusOK, svc.GetRecentCommits(intParam(r, "count", 10)))
	}
}

// POST /api/git/push {remote?, branch?, set_upstream?}
func (s *Server) handleGitPush(w http.ResponseWriter, r *http.Request) {
	svc := s.gitOrUnavailable(w)
	if svc == nil {
		return
	}
	data := jsonDict(r)
	remote, _ := data["remote"].(string)
	if remote == "" {
		remote = "origin"
	}
	branch, _ := data["branch"].(string)
	setUpstream, _ := data["set_upstream"].(bool)

	if !svc.IsGitRepo() {
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"success": false,
			"message": "当前目录不是有效的 git 仓库",
			"remote":  remote,
			"branch":  branch,
		})
		return
	}
	ok, message := svc.Push(remote, branch, setUpstream)
	status := http.StatusOK
	if !ok {
		status = http.StatusBadRequest
	}
	writeJSON(w, status, map[string]any{
		"success": ok,
		"message": message,
		"remote":  remote,
		"branch":  branch,
	})
}

// gitIndexBody 是 stage / unstage 共用的请求体：all 优先，否则 files 不能为空。
type gitIndexBody struct {
	All   bool
	Files []string
}

// gitIndexRequest 解析 stage / unstage 请求。服务不可用 / 非仓库 / 参数缺失时
// 已写出响应，返回 svc == nil。
func (s *Server) gitIndexRequest(w http.ResponseWriter, r *http.Request) (*git.Service, gitIndexBody) {
	svc := s.gitOrUnavailable(w)
	if svc == nil {
		return nil, gitIndexBody{}
	}
	var body gitIndexBody
	data := jsonDict(r)
	body.All, _ = data["all"].(bool)
	if raw, ok := data["files"].([]any); ok {
		for _, item := range raw {
			if p, _ := item.(string); p != "" {
				body.Files = append(body.Files, p)
			}
		}
	}
	if !svc.IsGitRepo() {
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"success": false, "message": "当前目录不是有效的 git 仓库",
		})
		return nil, gitIndexBody{}
	}
	if !body.All && len(body.Files) == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"success": false, "message": "缺少要操作的文件",
		})
		return nil, gitIndexBody{}
	}
	return svc, body
}

// writeGitResult 写 git 写操作结果：失败 400（对齐 push 端点），extra 并入响应体。
func writeGitResult(w http.ResponseWriter, ok bool, message string, extra map[string]any) {
	status := http.StatusOK
	if !ok {
		status = http.StatusBadRequest
	}
	body := map[string]any{"success": ok, "message": message}
	for k, v := range extra {
		body[k] = v
	}
	writeJSON(w, status, body)
}

// POST /api/git/stage {all?: bool, files?: string[]}
// 对应 git add：all 为整个工作区（add -A），否则只暂存 files（status 返回的条目）。
func (s *Server) handleGitStage(w http.ResponseWriter, r *http.Request) {
	svc, body := s.gitIndexRequest(w, r)
	if svc == nil {
		return
	}
	var ok bool
	var message string
	if body.All {
		ok, message = svc.AddAll()
	} else {
		ok, message = svc.Stage(body.Files)
	}
	writeGitResult(w, ok, message, nil)
}

// POST /api/git/unstage {all?: bool, files?: string[]}
// 对应 git reset（mixed）：all 清空暂存区，否则只把 files 移出暂存区；工作区不变。
func (s *Server) handleGitUnstage(w http.ResponseWriter, r *http.Request) {
	svc, body := s.gitIndexRequest(w, r)
	if svc == nil {
		return
	}
	var ok bool
	var message string
	if body.All {
		ok, message = svc.UnstageAll()
	} else {
		ok, message = svc.Unstage(body.Files)
	}
	writeGitResult(w, ok, message, nil)
}

// POST /api/git/commit {message?}
// 只提交已暂存内容，不 add 不 push；成功时 hash 为新提交。
func (s *Server) handleGitCommit(w http.ResponseWriter, r *http.Request) {
	svc := s.gitOrUnavailable(w)
	if svc == nil {
		return
	}
	message, _ := jsonDict(r)["message"].(string)
	ok, hash, msg := svc.Commit(message)
	writeGitResult(w, ok, msg, map[string]any{"hash": hash})
}

// POST /api/publish/system {message?}
func (s *Server) handlePublishSystem(w http.ResponseWriter, r *http.Request) {
	svc := s.gitOrUnavailable(w)
	if svc == nil {
		return
	}
	data := jsonDict(r)
	message, _ := data["message"].(string)

	result := svc.PublishSystem(message)
	status := http.StatusOK
	if result["success"] != true {
		status = http.StatusBadRequest
	}
	writeJSON(w, status, result)
}
