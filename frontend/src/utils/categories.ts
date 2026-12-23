// 分类输入解析与白名单比对：与后端 posts.ValidateCategories 一致（精确匹配、区分大小写）。

export function parseCategoryInput(raw: string): string[] {
  const seen = new Set<string>();
  const out: string[] = [];
  for (const part of raw.split(/[,，]/)) {
    const trimmed = part.trim();
    if (trimmed && !seen.has(trimmed)) {
      seen.add(trimmed);
      out.push(trimmed);
    }
  }
  return out;
}

export function findInvalidCategories(categories: string[], allowed: string[]): string[] {
  if (!allowed || allowed.length === 0) return [];
  const set = new Set(allowed);
  const out: string[] = [];
  for (const cat of categories) {
    if (!set.has(cat) && !out.includes(cat)) {
      out.push(cat);
    }
  }
  return out;
}
