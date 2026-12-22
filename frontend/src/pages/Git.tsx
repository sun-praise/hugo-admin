import { useState, useEffect, useCallback, useRef } from 'react';
import {
  GitCommit,
  GitBranch,
  RefreshCw,
  ChevronLeft,
  ChevronRight,
  CheckCircle2,
  XCircle,
  Upload,
  ListTree,
  AlertCircle,
  Plus,
  Minus,
  Loader2,
} from 'lucide-react';
import {
  getCommits,
  getPushes,
  getGitStatus,
  pushGit,
  stageGit,
  unstageGit,
  commitGit,
} from '../utils/api';
import type { Commit, PushRecord, GitStatus, GitIndexResponse } from '../utils/api';
import { commitSubject, groupChanges } from '../utils/git';

type Tab = 'status' | 'commits' | 'pushes';

const COMMIT_PAGE_SIZE = 20;
const PUSH_PAGE_SIZE = 20;

export default function Git() {
  const [tab, setTab] = useState<Tab>('status');

  // status state
  const [status, setStatus] = useState<GitStatus | null>(null);
  const [statusLoading, setStatusLoading] = useState(false);
  const [pushing, setPushing] = useState(false);
  const [pushError, setPushError] = useState<string | null>(null);
  const [setUpstream, setSetUpstream] = useState(false);

  // commits state
  const [commits, setCommits] = useState<Commit[]>([]);
  const [commitsLoading, setCommitsLoading] = useState(false);
  const [commitsCount, setCommitsCount] = useState(COMMIT_PAGE_SIZE);
  const [commitsHasMore, setCommitsHasMore] = useState(true);

  // pushes state
  const [pushes, setPushes] = useState<PushRecord[]>([]);
  const [pushPage, setPushPage] = useState(1);
  const [pushPagination, setPushPagination] = useState({
    total: 0,
    total_pages: 0,
    has_next: false,
    has_prev: false,
  });
  const [pushesLoading, setPushesLoading] = useState(false);

  const loadStatus = useCallback(async () => {
    setStatusLoading(true);
    try {
      const data = await getGitStatus();
      setStatus(data);
    } catch (e) {
      console.error('Failed to load git status:', e);
      setStatus({ success: false, has_changes: false, staged: [], unstaged: [], untracked: [], message: '加载失败' });
    } finally {
      setStatusLoading(false);
    }
  }, []);

  const loadCommits = useCallback(async (count: number) => {
    setCommitsLoading(true);
    try {
      const data = await getCommits(count);
      if (data.success) {
        setCommits(data.commits);
        setCommitsHasMore(data.commits.length >= count && count < 50);
      }
    } catch (e) {
      console.error('Failed to load commits:', e);
    } finally {
      setCommitsLoading(false);
    }
  }, []);

  const loadPushes = useCallback(async (page: number) => {
    setPushesLoading(true);
    try {
      const data = await getPushes(page, PUSH_PAGE_SIZE);
      if (data.success) {
        setPushes(data.pushes);
        setPushPage(data.page);
        setPushPagination({
          total: data.total,
          total_pages: data.total_pages,
          has_next: data.page < data.total_pages,
          has_prev: data.page > 1,
        });
      }
    } catch (e) {
      console.error('Failed to load pushes:', e);
    } finally {
      setPushesLoading(false);
    }
  }, []);

  // 使用 ref 保存最新分页状态，避免把它们加入依赖数组导致手动翻页时重复请求。
  const commitsCountRef = useRef(commitsCount);
  const pushPageRef = useRef(pushPage);
  useEffect(() => {
    commitsCountRef.current = commitsCount;
    pushPageRef.current = pushPage;
  }, [commitsCount, pushPage]);

  useEffect(() => {
    (async () => {
      if (tab === 'status') {
        await loadStatus();
      } else if (tab === 'commits') {
        await loadCommits(commitsCountRef.current);
      } else {
        await loadPushes(pushPageRef.current);
      }
    })();
  }, [tab, loadStatus, loadCommits, loadPushes]);

  function refresh() {
    if (tab === 'status') loadStatus();
    else if (tab === 'commits') loadCommits(commitsCount);
    else loadPushes(pushPage);
  }

  const handlePush = useCallback(async () => {
    setPushing(true);
    setPushError(null);
    try {
      const res = await pushGit(undefined, undefined, setUpstream);
      if (res.success) {
        // 成功：刷新 status + pushes(回到第一页)
        await Promise.all([loadStatus(), loadPushes(1)]);
      } else {
        setPushError(res.message || '推送失败');
      }
    } catch (e) {
      setPushError(e instanceof Error ? e.message : '推送失败');
    } finally {
      setPushing(false);
    }
  }, [setUpstream, loadStatus, loadPushes]);

  function loadMoreCommits() {
    const next = Math.min(commitsCount + COMMIT_PAGE_SIZE, 50);
    setCommitsCount(next);
    loadCommits(next);
  }

  function goPushPage(p: number) {
    const target = Math.max(1, Math.min(p, pushPagination.total_pages || 1));
    if (target !== pushPage) loadPushes(target);
  }

  const activeLoading =
    tab === 'status' ? statusLoading : tab === 'commits' ? commitsLoading : pushesLoading;

  return (
    <div>
      <div className="page-head flex items-center justify-between gap-3">
        <h1 className="m-0 text-[22px] font-semibold tracking-[-0.02em]">Git</h1>
        <button
          onClick={refresh}
          disabled={activeLoading}
          className="btn btn-ghost"
        >
          <RefreshCw className={`w-4 h-4 ${activeLoading ? 'animate-spin' : ''}`} />
          刷新
        </button>
      </div>

      {/* Tabs */}
      <div className="mt-6 flex gap-1 mb-6 bg-[#ebebeb] p-1 rounded-lg w-fit">
        <button
          onClick={() => setTab('status')}
          className={`flex items-center gap-2 px-4 py-2 rounded-md text-sm transition-colors ${
            tab === 'status' ? 'bg-white text-zinc-900 shadow-sm font-medium' : 'text-[#52525b] hover:text-zinc-900'
          }`}
        >
          <ListTree className="w-4 h-4" />
          状态
        </button>
        <button
          onClick={() => setTab('commits')}
          className={`flex items-center gap-2 px-4 py-2 rounded-md text-sm transition-colors ${
            tab === 'commits' ? 'bg-white text-zinc-900 shadow-sm font-medium' : 'text-[#52525b] hover:text-zinc-900'
          }`}
        >
          <GitCommit className="w-4 h-4" />
          提交记录
        </button>
        <button
          onClick={() => setTab('pushes')}
          className={`flex items-center gap-2 px-4 py-2 rounded-md text-sm transition-colors ${
            tab === 'pushes' ? 'bg-white text-zinc-900 shadow-sm font-medium' : 'text-[#52525b] hover:text-zinc-900'
          }`}
        >
          <GitBranch className="w-4 h-4" />
          推送记录
        </button>
      </div>

      {tab === 'status' ? (
        <StatusView
          status={status}
          loading={statusLoading}
          pushing={pushing}
          pushError={pushError}
          setUpstream={setUpstream}
          onSetUpstreamChange={setSetUpstream}
          onPush={handlePush}
          onReloadStatus={loadStatus}
          onCommitted={() => loadCommits(commitsCountRef.current)}
        />
      ) : tab === 'commits' ? (
        <CommitsView
          commits={commits}
          loading={commitsLoading}
          hasMore={commitsHasMore}
          onLoadMore={loadMoreCommits}
        />
      ) : (
        <PushesView
          pushes={pushes}
          loading={pushesLoading}
          pagination={pushPagination}
          page={pushPage}
          onPage={goPushPage}
        />
      )}
    </div>
  );
}

function StatusView({
  status,
  loading,
  pushing,
  pushError,
  setUpstream,
  onSetUpstreamChange,
  onPush,
  onReloadStatus,
  onCommitted,
}: {
  status: GitStatus | null;
  loading: boolean;
  pushing: boolean;
  pushError: string | null;
  setUpstream: boolean;
  onSetUpstreamChange: (v: boolean) => void;
  onPush: () => void;
  onReloadStatus: () => Promise<void>;
  onCommitted: () => Promise<void>;
}) {
  const [message, setMessage] = useState('');
  const [committing, setCommitting] = useState(false);
  // 暂存区操作进行中的 key：行级为文件路径，整组为 '*'；期间禁用所有暂存按钮
  const [indexBusy, setIndexBusy] = useState<string | null>(null);
  const [notice, setNotice] = useState<{ tone: 'success' | 'error'; text: string } | null>(null);

  if (loading && status === null) {
    return <EmptyState text="加载仓库状态..." />;
  }
  if (status === null) {
    return <EmptyState text="暂无状态" />;
  }
  if (!status.success) {
    return (
      <div className="rounded-[10px] border border-[#e4e4e7] bg-white p-6 flex items-start gap-3 text-red-700">
        <AlertCircle className="w-5 h-5 mt-0.5 shrink-0" />
        <div className="text-sm">{status.message || '当前目录不是有效的 git 仓库'}</div>
      </div>
    );
  }

  const groups = groupChanges(status);
  const stagedCount = groups.staged.length;
  const clean = stagedCount === 0 && groups.modified.length === 0 && groups.untracked.length === 0;
  const canCommit = stagedCount > 0 && !committing && indexBusy === null;

  // 暂存 / 取消暂存：串行执行，完成后刷新状态（提交说明草稿不受影响）
  async function runIndex(key: string, action: () => Promise<GitIndexResponse>) {
    setIndexBusy(key);
    setNotice(null);
    try {
      const res = await action();
      if (!res.success) throw new Error(res.message || '操作失败');
      await onReloadStatus();
    } catch (e) {
      setNotice({ tone: 'error', text: e instanceof Error ? e.message : '操作失败' });
    } finally {
      setIndexBusy(null);
    }
  }

  const stage = (files: string[]) =>
    runIndex(files.length === 1 ? files[0] : '*', () => stageGit(files));
  const unstage = (files?: string[]) =>
    runIndex(files && files.length === 1 ? files[0] : '*', () => unstageGit(files));

  async function handleCommit() {
    if (!canCommit) return;
    setCommitting(true);
    setNotice(null);
    try {
      const res = await commitGit(message);
      if (!res.success) throw new Error(res.message || '提交失败');
      setNotice({
        tone: 'success',
        text: `已提交 ${res.hash.slice(0, 7)}：${commitSubject(res.message)}`,
      });
      setMessage('');
      await Promise.all([onReloadStatus(), onCommitted()]);
    } catch (e) {
      setNotice({ tone: 'error', text: e instanceof Error ? e.message : '提交失败' });
    } finally {
      setCommitting(false);
    }
  }

  return (
    <div className="space-y-4">
      <div className="rounded-[10px] border border-[#e4e4e7] bg-white p-4">
        <div className="flex flex-wrap items-center justify-between gap-3">
          <div className="text-sm text-[#52525b]">
            {clean ? (
              <span className="inline-flex items-center gap-2 text-green-700">
                <CheckCircle2 className="w-4 h-4" />
                工作区干净
              </span>
            ) : (
              <span className="inline-flex items-center gap-2 text-amber-700">
                <AlertCircle className="w-4 h-4" />
                工作区有改动
              </span>
            )}
            {status.message && status.message !== '获取状态成功' && (
              <span className="ml-3 text-[#9ca3a8]">{status.message}</span>
            )}
          </div>
          <div className="flex items-center gap-3">
            <label className="flex items-center gap-2 text-sm text-[#52525b] select-none">
              <input
                type="checkbox"
                checked={setUpstream}
                onChange={(e) => onSetUpstreamChange(e.target.checked)}
                className="rounded border-[#e4e4e7]"
              />
              set-upstream (-u)
            </label>
            <button
              onClick={onPush}
              disabled={pushing}
              className="btn btn-primary"
            >
              <Upload className={`w-4 h-4 ${pushing ? 'animate-pulse' : ''}`} />
              {pushing ? '推送中...' : '推送'}
            </button>
          </div>
        </div>
        {pushError && (
          <div className="mt-3 text-sm text-red-700 flex items-start gap-2">
            <XCircle className="w-4 h-4 mt-0.5 shrink-0" />
            <span className="break-all">{pushError}</span>
          </div>
        )}
      </div>

      <div className="rounded-[10px] border border-[#e4e4e7] bg-white p-4">
        <div className="flex flex-wrap items-center justify-between gap-2 mb-2">
          <label htmlFor="git-commit-message" className="text-sm font-medium text-zinc-900">
            提交说明
          </label>
          <span className="text-xs text-[#71717a]">
            {stagedCount > 0 ? `将提交 ${stagedCount} 个已暂存文件` : '暂存区为空'}
          </span>
        </div>
        <textarea
          id="git-commit-message"
          value={message}
          onChange={(e) => setMessage(e.target.value)}
          onKeyDown={(e) => {
            if ((e.metaKey || e.ctrlKey) && e.key === 'Enter') {
              e.preventDefault();
              handleCommit();
            }
          }}
          rows={3}
          placeholder={
            stagedCount > 0
              ? '描述这次提交做了什么；留空则使用默认消息'
              : '先在下方暂存文件，再填写提交说明'
          }
          className="w-full resize-y rounded-lg border border-[#e4e4e7] bg-white px-3 py-2 text-sm text-zinc-900 placeholder:text-[#9ca3a8] focus:border-zinc-400 focus:outline-none focus:ring-2 focus:ring-zinc-900/10"
        />
        <div className="mt-3 flex flex-wrap items-center justify-between gap-3">
          <span className="text-xs text-[#9ca3a8]">Ctrl / ⌘ + Enter 提交</span>
          <button
            onClick={handleCommit}
            disabled={!canCommit}
            className="btn btn-primary"
          >
            <GitCommit className="w-4 h-4" />
            {committing ? '提交中...' : '提交'}
          </button>
        </div>
        {notice && (
          <div
            className={`mt-3 flex flex-wrap items-center justify-between gap-2 rounded-lg px-3 py-2 text-sm ${
              notice.tone === 'success' ? 'bg-green-50 text-green-800' : 'bg-red-50 text-red-700'
            }`}
          >
            <span className="flex items-start gap-2 min-w-0 break-all">
              {notice.tone === 'success' ? (
                <CheckCircle2 className="w-4 h-4 mt-0.5 shrink-0" />
              ) : (
                <XCircle className="w-4 h-4 mt-0.5 shrink-0" />
              )}
              {notice.text}
            </span>
            {notice.tone === 'success' && (
              <button
                onClick={onPush}
                disabled={pushing}
                className="btn btn-ghost btn-sm shrink-0"
              >
                <Upload className="w-3.5 h-3.5" />
                {pushing ? '推送中...' : '推送到远程'}
              </button>
            )}
          </div>
        )}
      </div>

      {clean ? (
        <EmptyState text="没有 staged / unstaged / untracked 改动" />
      ) : (
        <div className="rounded-[10px] border border-[#e4e4e7] bg-white overflow-hidden">
          {groups.staged.length > 0 && (
            <FileGroup
              title="已暂存 (staged)"
              tone="green"
              files={groups.staged}
              busy={indexBusy}
              row={{ label: '取消暂存', icon: 'minus', run: (f) => unstage([f]) }}
              allLabel="全部取消暂存"
              onAll={() => unstage()}
            />
          )}
          {groups.modified.length > 0 && (
            <FileGroup
              title="已修改 (unstaged)"
              tone="amber"
              files={groups.modified}
              busy={indexBusy}
              row={{ label: '暂存', icon: 'plus', run: (f) => stage([f]) }}
              allLabel="全部暂存"
              onAll={() => stage(groups.modified)}
            />
          )}
          {groups.untracked.length > 0 && (
            <FileGroup
              title="未跟踪 (untracked)"
              tone="gray"
              files={groups.untracked}
              busy={indexBusy}
              row={{ label: '暂存', icon: 'plus', run: (f) => stage([f]) }}
              allLabel="全部暂存"
              onAll={() => stage(groups.untracked)}
            />
          )}
        </div>
      )}
    </div>
  );
}

function FileGroup({
  title,
  tone,
  files,
  busy,
  row,
  allLabel,
  onAll,
}: {
  title: string;
  tone: 'green' | 'amber' | 'gray';
  files: string[];
  /** 正在执行的暂存区操作 key（文件路径或 '*'），非空时禁用本组所有按钮 */
  busy: string | null;
  row: { label: string; icon: 'plus' | 'minus'; run: (file: string) => void };
  allLabel: string;
  onAll: () => void;
}) {
  const toneClass =
    tone === 'green'
      ? 'bg-green-50 text-green-700'
      : tone === 'amber'
      ? 'bg-amber-50 text-amber-700'
      : 'bg-[#f4f4f5] text-[#3f3f46]';
  const Icon = row.icon === 'plus' ? Plus : Minus;
  return (
    <div>
      <div className={`flex items-center justify-between gap-2 px-4 py-2 text-xs font-medium border-b border-[#e4e4e7] ${toneClass}`}>
        <span>{title} · {files.length}</span>
        <button
          onClick={onAll}
          disabled={busy !== null}
          className="btn btn-ghost btn-sm shrink-0"
        >
          {allLabel}
        </button>
      </div>
      <ul className="divide-y divide-[#e4e4e7]">
        {files.map((f) => (
          <li key={f} className="flex items-center gap-3 px-4 py-2 hover:bg-[#f4f4f5] transition-colors">
            <span className="min-w-0 flex-1 font-mono text-sm text-[#3f3f46] break-all">{f}</span>
            <button
              onClick={() => row.run(f)}
              disabled={busy !== null}
              title={row.label}
              className="btn btn-ghost btn-sm shrink-0"
            >
              {busy === f ? <Loader2 className="animate-spin" /> : <Icon />}
              {row.label}
            </button>
          </li>
        ))}
      </ul>
    </div>
  );
}

function CommitsView({
  commits,
  loading,
  hasMore,
  onLoadMore,
}: {
  commits: Commit[];
  loading: boolean;
  hasMore: boolean;
  onLoadMore: () => void;
}) {
  if (loading && commits.length === 0) {
    return <EmptyState text="加载提交记录..." />;
  }
  if (commits.length === 0) {
    return <EmptyState text="暂无提交记录" />;
  }
  return (
    <div className="rounded-[10px] border border-[#e4e4e7] bg-white overflow-hidden">
      <ul className="divide-y divide-[#e4e4e7]">
        {commits.map((c) => (
          <li key={c.hash} className="p-4 hover:bg-[#f4f4f5] transition-colors">
            <div className="flex items-start justify-between gap-4">
              <div className="min-w-0 flex-1">
                <p className="font-medium text-zinc-900 truncate">{c.message}</p>
                <div className="flex flex-wrap items-center gap-x-3 gap-y-1 mt-1 text-sm text-[#52525b]">
                  <span className="font-mono text-xs text-[#52525b]">{c.hash.slice(0, 7)}</span>
                  <span>{c.author}</span>
                  <span title={c.date}>{relativeFromNow(c.date)}</span>
                  {c.refs && (
                    <span className="inline-flex items-center gap-1 px-2 py-0.5 bg-blue-50 text-blue-700 rounded text-xs">
                      <GitBranch className="w-3 h-3" />
                      {c.refs}
                    </span>
                  )}
                </div>
              </div>
              <div className="flex items-center gap-3 text-xs font-mono whitespace-nowrap shrink-0">
                <span className="text-[#52525b]">{c.stats.files} 文件</span>
                <span className="text-green-600">+{c.stats.insertions}</span>
                <span className="text-red-600">-{c.stats.deletions}</span>
              </div>
            </div>
          </li>
        ))}
      </ul>
      {hasMore && (
        <div className="p-3 border-t border-[#e4e4e7] text-center">
          <button
            onClick={onLoadMore}
            disabled={loading}
            className="btn btn-ghost"
          >
            {loading ? '加载中...' : '加载更多'}
          </button>
        </div>
      )}
    </div>
  );
}

function PushesView({
  pushes,
  loading,
  pagination,
  page,
  onPage,
}: {
  pushes: PushRecord[];
  loading: boolean;
  pagination: { total: number; total_pages: number; has_next: boolean; has_prev: boolean };
  page: number;
  onPage: (p: number) => void;
}) {
  if (loading && pushes.length === 0) {
    return <EmptyState text="加载推送记录..." />;
  }
  if (pushes.length === 0) {
    return <EmptyState text="暂无推送记录" />;
  }
  return (
    <div className="rounded-[10px] border border-[#e4e4e7] bg-white overflow-hidden">
      <ul className="divide-y divide-[#e4e4e7]">
        {pushes.map((p) => {
          const range = p.from_sha && p.to_sha ? `${p.from_sha.slice(0, 7)}..${p.to_sha.slice(0, 7)}` : p.to_sha ? `${p.to_sha.slice(0, 7)}` : '—';
          return (
            <li key={p.id} className="p-4 hover:bg-[#f4f4f5] transition-colors">
              <div className="flex items-start justify-between gap-4">
                <div className="min-w-0 flex-1">
                  <div className="flex items-center gap-2">
                    {p.success ? (
                      <CheckCircle2 className="w-4 h-4 text-green-600 shrink-0" />
                    ) : (
                      <XCircle className="w-4 h-4 text-red-600 shrink-0" />
                    )}
                    <p className={`font-medium truncate ${p.success ? 'text-zinc-900' : 'text-red-700'}`}>
                      {p.commit_message || (p.success ? '推送成功' : '推送失败')}
                    </p>
                  </div>
                  <div className="flex flex-wrap items-center gap-x-3 gap-y-1 mt-1 text-sm text-[#52525b]">
                    <span className="inline-flex items-center gap-1">
                      <GitBranch className="w-3 h-3" />
                      {p.remote}/{p.branch}
                    </span>
                    <span className="font-mono text-xs">{range}</span>
                    {p.success && p.commit_count > 0 && <span>{p.commit_count} 次提交</span>}
                    <span title={p.pushed_at_iso}>{relativeFromNow(p.pushed_at)}</span>
                  </div>
                  {!p.success && p.message && (
                    <p className="mt-1 text-xs text-red-600 truncate">{p.message}</p>
                  )}
                </div>
              </div>
            </li>
          );
        })}
      </ul>

      {pagination.total_pages > 1 && (
        <div className="flex items-center justify-between p-3 border-t border-[#e4e4e7]">
          <button
            onClick={() => onPage(page - 1)}
            disabled={!pagination.has_prev || loading}
            className="flex items-center gap-1 px-3 py-1.5 text-sm text-[#52525b] rounded hover:bg-[#f4f4f5] disabled:opacity-40 disabled:hover:bg-transparent"
          >
            <ChevronLeft className="w-4 h-4" />
            上一页
          </button>
          <span className="text-sm text-[#52525b]">
            第 {page} / {pagination.total_pages} 页（共 {pagination.total} 条）
          </span>
          <button
            onClick={() => onPage(page + 1)}
            disabled={!pagination.has_next || loading}
            className="flex items-center gap-1 px-3 py-1.5 text-sm text-[#52525b] rounded hover:bg-[#f4f4f5] disabled:opacity-40 disabled:hover:bg-transparent"
          >
            下一页
            <ChevronRight className="w-4 h-4" />
          </button>
        </div>
      )}
    </div>
  );
}

function EmptyState({ text }: { text: string }) {
  return (
    <div className="rounded-[10px] border border-[#e4e4e7] bg-white p-12 text-center text-[#9ca3a8]">
      {text}
    </div>
  );
}

/** ISO 字符串或 epoch 秒 -> "x 分钟前" 风格的相对时间。 */
function relativeFromNow(value: number | string): string {
  const ms = typeof value === 'string' ? new Date(value).getTime() : value * 1000;
  if (Number.isNaN(ms)) return String(value);
  const diff = Math.max(0, Date.now() - ms); // clamp 负数（时钟回拨）
  const sec = Math.floor(diff / 1000);
  if (sec < 60) return `${sec} 秒前`;
  const min = Math.floor(sec / 60);
  if (min < 60) return `${min} 分钟前`;
  const hr = Math.floor(min / 60);
  if (hr < 24) return `${hr} 小时前`;
  const day = Math.floor(hr / 24);
  if (day < 30) return `${day} 天前`;
  return new Date(ms).toLocaleDateString('zh-CN');
}
