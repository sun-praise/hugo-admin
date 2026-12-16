package mcpsrv

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/sun-praise/hugo-admin/v3/internal/git"
)

// maxDiffRunes 限制单次返回给模型的 diff 长度（字符数）。
const maxDiffRunes = 20000

var errGitUnavailable = errors.New("git 服务不可用")

// emptyIn 表示没有参数的工具。
type emptyIn struct{}

// gitCommitMessagePrompt 用到的消息角色；SDK v1.9 没有导出 Role 常量。
const roleUser mcp.Role = "user"

func (s *Server) gitService() (*git.Service, error) {
	if s.deps.Git == nil {
		return nil, errGitUnavailable
	}
	return s.deps.Git, nil
}

// ============ git_status ============

type gitStatusOut struct {
	Branch     string   `json:"branch,omitempty"` // detached HEAD 时为空
	HasChanges bool     `json:"has_changes"`
	Staged     []string `json:"staged"`
	Unstaged   []string `json:"unstaged"`
	Untracked  []string `json:"untracked"`
}

func (s *Server) gitStatus(_ context.Context, _ *mcp.CallToolRequest, _ emptyIn) (*mcp.CallToolResult, gitStatusOut, error) {
	svc, err := s.gitService()
	if err != nil {
		return nil, gitStatusOut{}, err
	}
	out, err := statusOf(svc)
	if err != nil {
		return nil, gitStatusOut{}, err
	}
	return nil, out, nil
}

// statusOf 把 git.Service.GetStatus 的 map 结果整理成带分支信息的结构。
func statusOf(svc *git.Service) (gitStatusOut, error) {
	res := svc.GetStatus()
	if res["success"] != true {
		return gitStatusOut{}, resultError("获取 git 状态失败", res)
	}
	return gitStatusOut{
		Branch:     svc.CurrentBranch(),
		HasChanges: res["has_changes"] == true,
		Staged:     stringList(res["staged"]),
		Unstaged:   stringList(res["unstaged"]),
		Untracked:  stringList(res["untracked"]),
	}, nil
}

// stringList 从 git.Service 的 map 结果里取字符串列表；缺失或为 nil 时给
// 空切片（输出里要是 [] 而不是 null）。
func stringList(v any) []string {
	if l, ok := v.([]string); ok && l != nil {
		return l
	}
	return []string{}
}

// resultError 把 git.Service 的 map 型失败结果转成 error。
func resultError(prefix string, res map[string]any) error {
	msg, _ := res["message"].(string)
	return fmt.Errorf("%s: %s", prefix, msg)
}

// ============ git_log ============

type gitLogIn struct {
	Count int `json:"count,omitzero" jsonschema:"返回的提交条数，默认 10，最大 50"`
}

type gitLogOut struct {
	Commits []git.CommitItem `json:"commits"`
}

func (s *Server) gitLog(_ context.Context, _ *mcp.CallToolRequest, in gitLogIn) (*mcp.CallToolResult, gitLogOut, error) {
	svc, err := s.gitService()
	if err != nil {
		return nil, gitLogOut{}, err
	}
	res := svc.GetRecentCommits(in.Count)
	if res["success"] != true {
		return nil, gitLogOut{}, resultError("获取提交记录失败", res)
	}
	commits, _ := res["commits"].([]git.CommitItem)
	if commits == nil {
		commits = []git.CommitItem{}
	}
	return nil, gitLogOut{Commits: commits}, nil
}

// ============ git_diff ============

type gitDiffIn struct {
	Staged   bool     `json:"staged,omitzero" jsonschema:"true 查看已暂存（git add 过）的改动；默认 false 看未暂存的改动"`
	StatOnly bool     `json:"stat_only,omitzero" jsonschema:"true 只返回文件级摘要（--stat），不含逐行 diff"`
	Paths    []string `json:"paths,omitempty" jsonschema:"只看这些路径（相对仓库根，即 search_posts 返回的 git_path）的改动"`
}

type gitDiffOut struct {
	Diff      string `json:"diff"`
	Truncated bool   `json:"truncated"`
	Note      string `json:"note,omitempty"`
}

func (s *Server) gitDiff(_ context.Context, _ *mcp.CallToolRequest, in gitDiffIn) (*mcp.CallToolResult, gitDiffOut, error) {
	svc, err := s.gitService()
	if err != nil {
		return nil, gitDiffOut{}, err
	}
	diff, err := svc.Diff(git.DiffOptions{Staged: in.Staged, StatOnly: in.StatOnly, Paths: in.Paths})
	if err != nil {
		return nil, gitDiffOut{}, err
	}
	out := gitDiffOut{Diff: diff}
	switch {
	case strings.TrimSpace(diff) == "":
		out.Diff, out.Note = "", "没有改动"
	default:
		out.Diff, out.Truncated = truncateRunes(diff, maxDiffRunes)
		if out.Truncated {
			out.Note = fmt.Sprintf("diff 过长，只返回前 %d 个字符（共 %d 个）；可用 paths 限定路径，或用 stat_only=true 只看摘要",
				maxDiffRunes, utf8.RuneCountInString(diff))
		}
	}
	return nil, out, nil
}

// truncateRunes 把 s 截到最多 limit 个字符，返回截断后的文本与是否截断。
func truncateRunes(s string, limit int) (string, bool) {
	if utf8.RuneCountInString(s) <= limit {
		return s, false
	}
	return string([]rune(s)[:limit]), true
}

// ============ git_commit ============

type gitCommitIn struct {
	Message string   `json:"message" jsonschema:"提交信息：首行为简短摘要，可跟空行与正文"`
	Paths   []string `json:"paths,omitempty" jsonschema:"要提交的路径（相对仓库根，如 content/post/hello/index.md，即 search_posts 返回的 git_path）；留空提交全部改动"`
}

func (s *Server) gitCommit(_ context.Context, _ *mcp.CallToolRequest, in gitCommitIn) (*mcp.CallToolResult, git.CommitResult, error) {
	svc, err := s.gitService()
	if err != nil {
		return nil, git.CommitResult{}, err
	}
	res, err := svc.CommitChanges(in.Message, in.Paths)
	if err != nil {
		// 最常见的一类：把 search_posts 的 path（相对 content 目录）当成了
		// 仓库相对路径。补一句提示，模型下一轮就能自己改对
		if strings.Contains(err.Error(), "did not match any files") {
			return nil, git.CommitResult{}, fmt.Errorf("%w；paths 必须相对仓库根（如 content/post/hello/index.md），"+
				"search_posts / read_post 返回的 path 相对 content 目录，请用它们返回的 git_path", err)
		}
		return nil, git.CommitResult{}, err
	}
	return nil, res, nil
}

// ============ git_push ============

type gitPushIn struct {
	Remote      string `json:"remote,omitempty" jsonschema:"远端名，默认 origin"`
	Branch      string `json:"branch,omitempty" jsonschema:"分支名，默认当前分支"`
	SetUpstream bool   `json:"set_upstream,omitzero" jsonschema:"是否同时设置上游分支（相当于 git push -u）"`
}

type gitPushOut struct {
	Remote  string `json:"remote"`
	Branch  string `json:"branch,omitempty"`
	Message string `json:"message"`
}

func (s *Server) gitPush(_ context.Context, _ *mcp.CallToolRequest, in gitPushIn) (*mcp.CallToolResult, gitPushOut, error) {
	svc, err := s.gitService()
	if err != nil {
		return nil, gitPushOut{}, err
	}
	remote := cmp.Or(in.Remote, "origin")
	if !svc.IsGitRepo() {
		return nil, gitPushOut{}, errors.New("当前目录不是有效的 git 仓库")
	}
	ok, message := svc.Push(remote, in.Branch, in.SetUpstream)
	if !ok {
		return nil, gitPushOut{}, errors.New(message)
	}
	return nil, gitPushOut{Remote: remote, Branch: cmp.Or(in.Branch, svc.CurrentBranch()), Message: message}, nil
}

// ============ prompt: git_commit_message ============

// gitCommitMessagePrompt 把当前改动（状态 + 已暂存/未暂存 diff）与最近几条
// 提交给模型，让它起草提交信息。未跟踪文件不在 diff 里，提示模型按需读取。
func (s *Server) gitCommitMessagePrompt(_ context.Context, _ *mcp.GetPromptRequest) (*mcp.GetPromptResult, error) {
	svc, err := s.gitService()
	if err != nil {
		return nil, err
	}
	st, err := statusOf(svc)
	if err != nil {
		return nil, err
	}

	var b strings.Builder
	if !st.HasChanges {
		b.WriteString("博客仓库当前没有改动，不需要提交信息。请直接告诉用户：没有可提交的改动。\n")
		return commitMessagePrompt(b.String()), nil
	}
	b.WriteString("下面是博客仓库当前的改动。请起草一条提交信息：首行是不超过 50 个字的简短摘要，" +
		"沿用「最近提交」里既有提交信息的风格；确有必要再用空行接正文说明。" +
		"只输出提交信息本身，不要解释，也不要调用任何工具。\n\n")

	b.WriteString("## 最近提交\n")
	commits, _ := svc.GetRecentCommits(5)["commits"].([]git.CommitItem)
	if len(commits) == 0 {
		b.WriteString("（还没有提交记录）\n")
	}
	for _, c := range commits {
		fmt.Fprintf(&b, "- %s %s\n", shortHash(c.Hash), c.Message)
	}
	b.WriteString("\n")

	fmt.Fprintf(&b, "## 当前状态\n- 分支: %s\n", cmp.Or(st.Branch, "（detached HEAD）"))
	fmt.Fprintf(&b, "- 已暂存: %s\n", listOrNone(st.Staged))
	fmt.Fprintf(&b, "- 未暂存: %s\n", listOrNone(st.Unstaged))
	fmt.Fprintf(&b, "- 未跟踪: %s\n\n", listOrNone(st.Untracked))

	b.WriteString("## 改动内容\n")
	for _, sec := range []struct {
		title  string
		staged bool
	}{{"已暂存", true}, {"未暂存", false}} {
		diff, err := svc.Diff(git.DiffOptions{Staged: sec.staged})
		if err != nil {
			return nil, err
		}
		fmt.Fprintf(&b, "### %s\n", sec.title)
		if strings.TrimSpace(diff) == "" {
			b.WriteString("（无）\n\n")
			continue
		}
		text, truncated := truncateRunes(diff, maxDiffRunes)
		fmt.Fprintf(&b, "```diff\n%s```\n", text)
		if truncated {
			fmt.Fprintf(&b, "（diff 过长已截断，只保留前 %d 个字符；完整内容可让用户用 git_diff 分路径查看）\n", maxDiffRunes)
		}
		b.WriteString("\n")
	}
	if len(st.Untracked) > 0 {
		fmt.Fprintf(&b, "未跟踪的新文件不在上面的 diff 里，需要了解内容时用 read_post 读取：%s\n",
			strings.Join(st.Untracked, "、"))
	}
	return commitMessagePrompt(b.String()), nil
}

func commitMessagePrompt(text string) *mcp.GetPromptResult {
	return &mcp.GetPromptResult{
		Description: "根据博客仓库当前改动起草提交信息",
		Messages: []*mcp.PromptMessage{
			{Role: roleUser, Content: &mcp.TextContent{Text: text}},
		},
	}
}

func listOrNone(items []string) string {
	if len(items) == 0 {
		return "（无）"
	}
	return strings.Join(items, "、")
}

func shortHash(hash string) string {
	return hash[:min(len(hash), 7)]
}
