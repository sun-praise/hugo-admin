import type { GitStatus } from './api';

export interface ChangeGroups {
  staged: string[];
  modified: string[];
  untracked: string[];
}

/**
 * 把 ``/api/git/status`` 的三个列表整理成界面分组。
 * 后端沿用 Python 语义：未跟踪文件（``?? ``）同时出现在 ``unstaged`` 与 ``untracked``，
 * 这里把未跟踪项从「已修改」里剔掉，避免同一文件在两组里各出现一次。
 */
export function groupChanges(
  status: Pick<GitStatus, 'staged' | 'unstaged' | 'untracked'>,
): ChangeGroups {
  const untracked = status.untracked ?? [];
  const untrackedSet = new Set(untracked);
  return {
    staged: status.staged ?? [],
    modified: (status.unstaged ?? []).filter((f) => !untrackedSet.has(f)),
    untracked,
  };
}

/** 提交成功的后端消息形如 ``提交成功: <message>``，这里取出 message 供界面展示。 */
export function commitSubject(backendMessage: string): string {
  return backendMessage.replace(/^提交成功: /, '');
}
