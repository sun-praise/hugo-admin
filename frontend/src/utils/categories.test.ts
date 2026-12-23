import { describe, expect, it } from 'vitest';
import { findInvalidCategories, parseCategoryInput } from './categories';

describe('parseCategoryInput', () => {
  it('支持中英文逗号、去空白与去重', () => {
    expect(parseCategoryInput('编程， DevOps , AI,编程,, ')).toEqual(['编程', 'DevOps', 'AI']);
    expect(parseCategoryInput('  ')).toEqual([]);
  });
});

describe('findInvalidCategories', () => {
  it('白名单为空时不限制', () => {
    expect(findInvalidCategories(['随笔'], [])).toEqual([]);
  });

  it('精确区分大小写并去重返回非法项', () => {
    expect(findInvalidCategories(['devops', '随笔', 'AI', 'devops'], ['DevOps', 'AI'])).toEqual(['devops', '随笔']);
    expect(findInvalidCategories(['DevOps', 'AI'], ['DevOps', 'AI'])).toEqual([]);
  });
});
