import { describe, expect, it } from 'vitest';
import { commitSubject, groupChanges } from './git';

describe('groupChanges', () => {
  it('未跟踪文件只归入 untracked，不再重复出现在 modified', () => {
    const g = groupChanges({
      staged: ['content/post/d.md'],
      unstaged: ['content/post/b.md', 'content/post/c.md'],
      untracked: ['content/post/c.md'],
    });
    expect(g).toEqual({
      staged: ['content/post/d.md'],
      modified: ['content/post/b.md'],
      untracked: ['content/post/c.md'],
    });
  });

  it('列表缺失 / null 时给出空数组（兼容旧后端或缓存）', () => {
    const g = groupChanges({
      staged: undefined as unknown as string[],
      unstaged: null as unknown as string[],
      untracked: null as unknown as string[],
    });
    expect(g).toEqual({ staged: [], modified: [], untracked: [] });
  });

  it('工作区干净时三组都为空', () => {
    expect(groupChanges({ staged: [], unstaged: [], untracked: [] })).toEqual({
      staged: [],
      modified: [],
      untracked: [],
    });
  });

  it('已暂存且又有新修改的文件同时出现在 staged 与 modified', () => {
    const g = groupChanges({ staged: ['a.md'], unstaged: ['a.md'], untracked: [] });
    expect(g.staged).toEqual(['a.md']);
    expect(g.modified).toEqual(['a.md']);
  });
});

describe('commitSubject', () => {
  it('剥掉后端的「提交成功: 」前缀', () => {
    expect(commitSubject('提交成功: feat: 新文章')).toBe('feat: 新文章');
  });

  it('前缀不存在时原样返回', () => {
    expect(commitSubject('提交失败: x')).toBe('提交失败: x');
  });
});
