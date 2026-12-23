import { useState, useEffect, useRef, useMemo, useCallback, useContext } from 'react';
import { useParams, Link } from 'react-router-dom';
import {
  Save,
  Upload,
  FileCode,
  Link2,
  Image,
  Bold,
  Italic,
  Heading,
  List,
  ListOrdered,
  Quote,
  Code,
  Table,
  X,
  ArrowLeftRight,
  Sparkles,
  Wand2,
  Headphones,
  PanelRight,
  PanelRightOpen,
  PanelRightClose,
} from 'lucide-react';
import { toast } from '../utils/toast';
import { get, post } from '../utils/api';
import {
  generateArticleTTS,
  deleteArticleTTS,
  getTTSStatus,
} from '../utils/api';
import { renderMarkdown, escapeHtml } from '../utils/markdown';
import { MermaidSourceCache } from '../utils/mermaidSource';
import {
  getLocalStorage,
  getPaneDisplayClasses,
  readPreviewCollapsed,
  writePreviewCollapsed,
  type MobilePane,
} from '../utils/previewCollapse';
import type { Mermaid } from 'mermaid';
import type { FileData, ImageItem, Backlink, Frontmatter, Settings } from '../types';
import { findInvalidCategories, parseCategoryInput } from '../utils/categories';
import { useEvents } from '../hooks/useEvents';
import { AssistPanel, type EditorSelection } from '../components/AssistPanel/AssistPanel';
import { useAssist } from '../components/AssistPanel/useAssist';
import { InlineEditOverlay } from '../components/InlineEdit/Overlay';
import {
  DEFAULT_TASK_CONFIG,
  type AssistTask,
  type AssistTaskConfig,
} from '../components/AssistPanel/types';
import type { ReplaceRecord } from '../utils/selectionReplace';
import {
  rangeMatches,
  replaceTextareaRange,
  undoTextareaReplace,
} from '../utils/selectionReplace';
import { ConflictModal } from '../components/ConflictModal';
import { PaletteBridgeContext, type PalettePost } from '../components/PaletteBridgeContext';

// Mermaid is heavy (~800KB); load it lazily and only when the preview
// actually contains a ```mermaid block. Initialised once per session.
let mermaidPromise: Promise<Mermaid> | null = null;

// 图表源码缓存以 DOM 节点为键，跨 Editor 实例共享也安全。放模块级而不是
// useRef(new ...)，避免每次渲染都新建一个马上被丢弃的实例。
const mermaidSourceCache = new MermaidSourceCache();

// 选区辅助触发阈值与上下文半径（与后端 /api/ai/assist 的上限对齐）
const ASSIST_DEBOUNCE_MS = 500;
const ASSIST_MIN_SELECTION = 2;
const ASSIST_MAX_SELECTION = 5000;
const ASSIST_CONTEXT_RADIUS = 600;

function loadMermaid(): Promise<Mermaid> {
  if (!mermaidPromise) {
    mermaidPromise = import('mermaid')
      .then((mod) => {
        const api = mod.default;
        api.initialize({
          startOnLoad: false,
          theme: 'default',
          // strict: mermaid runs after DOMPurify on the markdown body, so we
          // must not let diagram source inject arbitrary HTML/links. Mermaid
          // escapes/encodes under strict mode; 'loose' would bypass sanitiser.
          securityLevel: 'strict',
          fontFamily: 'inherit',
        });
        return api;
      })
      .catch((error) => {
        // Clear the cache so a transient chunk-load failure (offline, deploy
        // in progress) can be retried on the next preview update instead of
        // sticking the session on a rejected promise.
        mermaidPromise = null;
        throw error;
      });
  }
  return mermaidPromise;
}

export default function Editor() {
  const { filePath, '*': restPath } = useParams();
  // navigate not used in this page
  const fullPath = restPath ? `${filePath}/${restPath}` : filePath || '';

  const [content, setContent] = useState('');
  const [originalContent, setOriginalContent] = useState('');
  const [preview, setPreview] = useState('');

  const [loading, setLoading] = useState(false);
  const [saving, setSaving] = useState(false);
  const [publishing, setPublishing] = useState(false);
  const [isPublished, setIsPublished] = useState(false);
  const [showImageManager, setShowImageManager] = useState(false);
  const [showFrontmatterDrawer, setShowFrontmatterDrawer] = useState(false);
  const [showBacklinks, setShowBacklinks] = useState(false);
  const [backlinks, setBacklinks] = useState<Backlink[]>([]);
  const [frontmatter, setFrontmatter] = useState<Frontmatter>({});
  const [originalFrontmatter, setOriginalFrontmatter] = useState<Frontmatter>({});
  const hasChanges = useMemo(
    () => content !== originalContent || JSON.stringify(frontmatter) !== JSON.stringify(originalFrontmatter),
    [content, originalContent, frontmatter, originalFrontmatter],
  );
  const [fmEdit, setFmEdit] = useState<Record<string, string>>({});
  const [fmTagsStr, setFmTagsStr] = useState('');
  const [fmCategoriesStr, setFmCategoriesStr] = useState('');
  const [allowedCategories, setAllowedCategories] = useState<string[]>([]);
  const [fmDateLocal, setFmDateLocal] = useState('');
  const [fmExtraFields, setFmExtraFields] = useState<Array<{ key: string; value: string }>>([]);
  const [images, setImages] = useState<ImageItem[]>([]);
  const textareaRef = useRef<HTMLTextAreaElement>(null);
  const previewRef = useRef<HTMLDivElement>(null);
  const saveFileRef = useRef<(force?: boolean) => Promise<void>>(async () => {});
  const insertMarkdownRef = useRef<(type: string) => void>(() => {});
  const insertPostRef = useRef<(post: PalettePost) => void>(() => {});
  const [generatingCover, setGeneratingCover] = useState(false);
  const [generatingFm, setGeneratingFm] = useState(false);
  // 窄屏下低频 AI 操作收进菜单,常驻按钮只留高频操作
  const [aiMenuOpen, setAiMenuOpen] = useState(false);
  const [mobilePane, setMobilePane] = useState<MobilePane>('edit');
  // 预览栏可收起：收起后桌面端编辑器占满整行，窄屏回到单栏编辑态。
  // 记住上次选择，避免每打开一篇文章都要重按一次。
  const [previewCollapsed, setPreviewCollapsed] = useState<boolean>(
    () => readPreviewCollapsed(getLocalStorage()),
  );
  useEffect(() => {
    writePreviewCollapsed(getLocalStorage(), previewCollapsed);
  }, [previewCollapsed]);

  useEffect(() => {
    get<{ success: boolean; settings?: Settings }>('/api/settings')
      .then((data) => {
        setAllowedCategories(data.settings?.posts?.allowed_categories ?? []);
      })
      .catch(() => {
        // 白名单提示为辅助功能：拉取失败不阻塞编辑器
      });
  }, []);
  const togglePreview = useCallback(() => {
    const next = !previewCollapsed;
    setPreviewCollapsed(next);
    // 窄屏没有双栏，展开后直接切到预览页签，否则按钮看起来没反应
    if (!next) setMobilePane('preview');
  }, [previewCollapsed]);
  const [fileMtime, setFileMtime] = useState<number | null>(null);
  const [conflictRemoteContent, setConflictRemoteContent] = useState<string | null>(null);

  // TTS 语音播报
  const eventsRef = useEvents();
  const [ttsAvailable, setTtsAvailable] = useState(false);
  const [ttsVoices, setTtsVoices] = useState<string[]>([]);
  const [generatingTts, setGeneratingTts] = useState(false);
  const [ttsProgress, setTtsProgress] = useState<{ stage: string; percent: number; message: string } | null>(null);
  const [ttsVoice, setTtsVoice] = useState('');
  const [ttsSpeed, setTtsSpeed] = useState(1.0);


  // 选区 AI 辅助面板
  const {
    tasks: assistTasks,
    assist,
    retry: retryAssist,
    regenerate: regenerateAssist,
    reset: resetAssist,
    setEnabled: setAssistEnabled,
    disableTask: disableAssistTask,
  } = useAssist();
  const [assistSelection, setAssistSelection] = useState<EditorSelection | null>(null);
  const [assistOpen, setAssistOpen] = useState(false);
  const [assistTaskConfig, setAssistTaskConfig] = useState<AssistTaskConfig>(() => {
    try {
      const saved = localStorage.getItem('assist-task-config');
      if (saved) {
        return { ...DEFAULT_TASK_CONFIG, ...(JSON.parse(saved) as Partial<AssistTaskConfig>) };
      }
    } catch {
      // 损坏的配置回退到默认值
    }
    return DEFAULT_TASK_CONFIG;
  });
  const assistTimerRef = useRef<number | null>(null);
  const lastAssistKeyRef = useRef<string | null>(null);
  const undoStackRef = useRef<ReplaceRecord[]>([]);
  const [undoCount, setUndoCount] = useState(0);
  const contentRef = useRef(content);
  useEffect(() => {
    contentRef.current = content;
  }, [content]);

  // 任务开关配置同步到 useAssist（决定 assist 实际运行哪些任务）
  useEffect(() => {
    setAssistEnabled(assistTaskConfig);
  }, [assistTaskConfig, setAssistEnabled]);

  const toggleAssistTask = useCallback(
    (task: AssistTask, enabled: boolean) => {
      const next = { ...assistTaskConfig, [task]: enabled };
      setAssistTaskConfig(next);
      try {
        localStorage.setItem('assist-task-config', JSON.stringify(next));
      } catch {
        // localStorage 不可用时仅本次会话生效
      }
      if (enabled) {
        // 当前选区存在且该任务尚无结果时，启用即补发
        if (assistTasks[task].status === 'idle') retryAssist(task, contentRef.current);
      } else {
        disableAssistTask(task);
      }
    },
    [assistTaskConfig, assistTasks, retryAssist, disableAssistTask],
  );

  const currentFile = fullPath;

  // 全局 ⌘K 面板的编辑器侧桥:注册插入回调后,编辑页内 ⌘K 即为"插入引用"模式
  const { setInsertHandler, open: openRefPalette } = useContext(PaletteBridgeContext);

  // audioUrl 直接从 frontmatter.audio 派生，避免在 effect 里 setState（react-hooks/set-state-in-effect）
  const audioUrl = typeof frontmatter.audio === 'string' ? frontmatter.audio : '';

  const updatePreview = useCallback(() => {
    // [文本]({{< ref "path" >}}) 要先于 markdown 渲染替换成链接:
    // marked 会把 shortcode 里的 < > 转义掉,渲染后再匹配就来不及了。
    // 裸 ref shortcode 仍走下方渲染后替换。
    const src = (content || '').replace(
      /\[([^\]]*)\]\(\{\{<\s*ref\s+"([^"]+)"\s*>\}\}\)/g,
      (_: string, text: string, path: string) => {
        const p = escapeHtml(path);
        return `<a href="/editor/${p}" target="_blank" class="inline-flex items-center px-2 py-0.5 rounded bg-blue-50 text-blue-700 hover:bg-blue-100 text-sm" title="点击编辑: ${p}">🔗 ${text}</a>`;
      },
    );
    // The preview mirrors the author's own post, so keep raw <iframe> embeds
    // (Bilibili/YouTube/...). AIChat deliberately leaves `embeds` off.
    let html = renderMarkdown(src, { mermaid: true, embeds: true });
    if (currentFile) {
      const articleDir = currentFile.replace(/[^/]+$/, '');
      html = html.replace(/<img\s+src="([^"]+)"/g, (_, src) => {
        if (!src.startsWith('http://') && !src.startsWith('https://') && !src.startsWith('/')) {
          src = `/content/${articleDir}${src}`;
        }
        return `<img src="${src}"`;
      });
    }
    const esc = (s: string) => s.replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;').replace(/"/g, '&quot;');
    html = html.replace(/\{\{&lt;\s*ref\s+"([^"]+)"\s*&gt;\}\}/g, (_: string, path: string) => {
      const p = esc(path);
      return `<a href="/editor/${p}" target="_blank" class="inline-flex items-center px-2 py-0.5 rounded bg-blue-50 text-blue-700 hover:bg-blue-100 text-sm" title="点击编辑: ${p}">🔗 ${p}</a>`;
    });
    html = html.replace(/\{\{<\s*ref\s+"([^"]+)"\s*>\}\}/g, (_: string, path: string) => {
      const p = esc(path);
      return `<a href="/editor/${p}" target="_blank" class="inline-flex items-center px-2 py-0.5 rounded bg-blue-50 text-blue-700 hover:bg-blue-100 text-sm" title="点击编辑: ${p}">🔗 ${p}</a>`;
    });
    setPreview(html);
  }, [content, currentFile]);

  const loadBacklinks = useCallback(async () => {
    if (!currentFile) return;
    try {
      const data = await get<{ backlinks: Backlink[] }>(`/api/references/backlinks?path=${encodeURIComponent(currentFile)}`);
      setBacklinks(data.backlinks || []);
    } catch (error) {
      console.error('Failed to load backlinks:', error);
    }
  }, [currentFile]);

  const loadImages = useCallback(async () => {
    if (!currentFile) return;
    try {
      const data = await post<{ success: boolean; images?: ImageItem[] }>('/api/image/list', { article_path: currentFile });
      if (data.success) {
        setImages(data.images || []);
      }
    } catch (error) {
      console.error('Failed to load images:', error);
    }
  }, [currentFile]);

  useEffect(() => {
    function handleKeyDown(e: KeyboardEvent) {
      if ((e.ctrlKey || e.metaKey) && e.key === 's') {
        e.preventDefault();
        if (hasChanges && !saving) saveFileRef.current();
      }
      if ((e.ctrlKey || e.metaKey) && e.key === 'b') {
        e.preventDefault();
        insertMarkdownRef.current('bold');
      }
      if ((e.ctrlKey || e.metaKey) && e.key === 'i') {
        e.preventDefault();
        insertMarkdownRef.current('italic');
      }
    }
    document.addEventListener('keydown', handleKeyDown);
    return () => document.removeEventListener('keydown', handleKeyDown);
  }, [hasChanges, saving]);

  function syncFmEdit(fm: Frontmatter) {
    const reserved = ['tags', 'categories'];
    const edit: Record<string, string> = {};
    for (const [k, v] of Object.entries(fm)) {
      if (!reserved.includes(k)) {
        edit[k] = typeof v === 'boolean' ? String(v) : String(v || '');
      }
    }
    edit.title = edit.title || '';
    edit.date = edit.date || '';
    edit.draft = edit.draft || 'true';
    edit.cover = edit.cover || '';
    edit.image = edit.image || '';
    edit.description = edit.description || '';

    setFmEdit(edit);
    setFmTagsStr(Array.isArray(fm.tags) ? fm.tags.join(', ') : (fm.tags || '') as string);
    setFmCategoriesStr(Array.isArray(fm.categories) ? fm.categories.join(', ') : (fm.categories || '') as string);

    setFmDateLocal('');
    if (edit.date) {
      const d = new Date(edit.date);
      if (!isNaN(d.getTime())) {
        const pad = (n: number) => String(n).padStart(2, '0');
        setFmDateLocal(`${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}T${pad(d.getHours())}:${pad(d.getMinutes())}`);
      }
    }

    const coreKeys = ['title', 'date', 'draft', 'tags', 'categories', 'cover', 'image', 'description'];
    const extra: Array<{ key: string; value: string }> = [];
    for (const [k, v] of Object.entries(fm)) {
      if (!coreKeys.includes(k)) {
        extra.push({ key: k, value: typeof v === 'object' ? JSON.stringify(v) : String(v) });
      }
    }
    setFmExtraFields(extra);
  }

  function applyFrontmatter() {
    const fm: Frontmatter = {};
    for (const [k, v] of Object.entries(fmEdit)) {
      if (v !== '' && v !== undefined && v !== null) {
        if (k === 'draft') {
          fm[k] = v === 'true';
        } else {
          fm[k] = v;
        }
      }
    }
    if (fmTagsStr.trim()) {
      fm.tags = fmTagsStr.split(',').map((s) => s.trim()).filter(Boolean);
    }
    if (fmCategoriesStr.trim()) {
      fm.categories = parseCategoryInput(fmCategoriesStr);
    }
    for (const field of fmExtraFields) {
      if (field.key.trim()) {
        fm[field.key.trim()] = field.value;
      }
    }
    setFrontmatter(fm);
    setShowFrontmatterDrawer(false);
  }

  const insertMarkdown = useCallback((type: string) => {
    const textarea = textareaRef.current;
    if (!textarea) return;
    const start = textarea.selectionStart;
    const end = textarea.selectionEnd;
    const selectedText = content.substring(start, end);
    let insertion = '';
    let cursorOffset = 0;

    switch (type) {
      case 'bold':
        insertion = `**${selectedText || '粗体文本'}**`;
        cursorOffset = selectedText ? insertion.length : 2;
        break;
      case 'italic':
        insertion = `*${selectedText || '斜体文本'}*`;
        cursorOffset = selectedText ? insertion.length : 1;
        break;
      case 'heading':
        insertion = `## ${selectedText || '标题'}`;
        cursorOffset = selectedText ? insertion.length : 3;
        break;
      case 'link':
        insertion = `[${selectedText || '链接文本'}](url)`;
        cursorOffset = selectedText ? insertion.length - 4 : insertion.length - 5;
        break;
      case 'image':
        insertion = `![${selectedText || '图片描述'}](图片地址)`;
        cursorOffset = selectedText ? insertion.length - 6 : insertion.length - 11;
        break;
      case 'ul':
        insertion = `- ${selectedText || '列表项'}`;
        cursorOffset = insertion.length;
        break;
      case 'ol':
        insertion = `1. ${selectedText || '列表项'}`;
        cursorOffset = insertion.length;
        break;
      case 'quote':
        insertion = `> ${selectedText || '引用内容'}`;
        cursorOffset = insertion.length;
        break;
      case 'code':
        if (selectedText.includes('\n')) {
          insertion = `\`\`\`\n${selectedText || '代码'}\n\`\`\``;
          cursorOffset = selectedText ? insertion.length - 4 : 4;
        } else {
          insertion = `\`${selectedText || '代码'}\``;
          cursorOffset = selectedText ? insertion.length : 1;
        }
        break;
      case 'table':
        insertion = `| 列1 | 列2 | 列3 |\n| --- | --- | --- |\n| 内容 | 内容 | 内容 |`;
        cursorOffset = insertion.length;
        break;
    }

    const newContent = content.substring(0, start) + insertion + content.substring(end);
    setContent(newContent);
    requestAnimationFrame(() => {
      textarea.focus();
      textarea.setSelectionRange(start + cursorOffset, start + cursorOffset);
    });
  }, [content]);

  // ---- 选区 AI 辅助 ----

  const onAssistSelectionSettled = useCallback(() => {
    const ta = textareaRef.current;
    if (!ta) return;
    const start = ta.selectionStart;
    const end = ta.selectionEnd;
    const length = end - start;
    if (length < ASSIST_MIN_SELECTION || length > ASSIST_MAX_SELECTION) return;
    const text = ta.value.substring(start, end);
    if (!text.trim()) return;

    // 选区未变时不重发请求（方向键/点击都会触发 select 事件）
    const key = `${start}:${end}:${text}`;
    if (lastAssistKeyRef.current === key) return;
    lastAssistKeyRef.current = key;

    const contextBefore = ta.value.substring(Math.max(0, start - ASSIST_CONTEXT_RADIUS), start);
    const contextAfter = ta.value.substring(end, Math.min(ta.value.length, end + ASSIST_CONTEXT_RADIUS));

    setAssistSelection({ start, end, text, contextBefore, contextAfter });
    setAssistOpen(true);
    assist({ text, contextBefore, contextAfter }, ta.value);
  }, [assist]);

  useEffect(() => {
    const ta = textareaRef.current;
    if (!ta) return;
    const schedule = () => {
      if (assistTimerRef.current !== null) window.clearTimeout(assistTimerRef.current);
      assistTimerRef.current = window.setTimeout(() => {
        assistTimerRef.current = null;
        onAssistSelectionSettled();
      }, ASSIST_DEBOUNCE_MS);
    };
    const events: (keyof HTMLElementEventMap)[] = ['select', 'keyup', 'mouseup'];
    events.forEach((e) => ta.addEventListener(e, schedule));
    return () => {
      if (assistTimerRef.current !== null) {
        window.clearTimeout(assistTimerRef.current);
        assistTimerRef.current = null;
      }
      events.forEach((e) => ta.removeEventListener(e, schedule));
    };
  }, [onAssistSelectionSettled]);

  const closeAssistPanel = useCallback(() => {
    setAssistOpen(false);
    // 重置去重 key，用户重新选中同一段文字时面板会再次弹出
    lastAssistKeyRef.current = null;
    resetAssist();
  }, [resetAssist]);

  const toggleAssistPanel = useCallback(() => {
    setAssistOpen((prev) => {
      if (prev) {
        lastAssistKeyRef.current = null;
        resetAssist();
        return false;
      }
      // 允许重新选中同一段文字时再次触发（可能命中缓存，无额外请求）
      lastAssistKeyRef.current = null;
      return true;
    });
  }, [resetAssist]);

  const applyAssistReplacement = useCallback(
    (start: number, end: number, newText: string, expectedOld?: string): ReplaceRecord | null => {
      const ta = textareaRef.current;
      if (!ta) return null;
      if (expectedOld !== undefined && ta.value.substring(start, end) !== expectedOld) {
        toast('选区已变化，未应用替换');
        return null;
      }
      const record = replaceTextareaRange(ta, start, end, newText);
      if (!record) return null;
      setContent(
        contentRef.current.substring(0, start) + newText + contentRef.current.substring(end),
      );
      undoStackRef.current.push(record);
      setUndoCount(undoStackRef.current.length);
      return record;
    },
    [],
  );

  const undoAssistApply = useCallback((): ReplaceRecord | null => {
    const ta = textareaRef.current;
    const stack = undoStackRef.current;
    while (stack.length > 0) {
      const record = stack[stack.length - 1];
      stack.pop();
      if (!ta || !rangeMatches(ta, record.start, record.end, record.newText)) {
        // 该记录已被原生撤销或后续编辑覆盖，跳过
        continue;
      }
      undoTextareaReplace(ta, record);
      setContent(
        contentRef.current.substring(0, record.start) +
          record.oldText +
          contentRef.current.substring(record.end),
      );
      setUndoCount(stack.length);
      return record;
    }
    setUndoCount(0);
    return null;
  }, []);

  // ---- 快速编辑（浮动 ✨ 弹窗，与选区辅助面板并存） ----

  function applyInlineEdit(revisedText: string, anchorStart: number, anchorEnd: number) {
    const textarea = textareaRef.current;
    if (!textarea) return;
    const newContent =
      content.substring(0, anchorStart) + revisedText + content.substring(anchorEnd);
    setContent(newContent);
    requestAnimationFrame(() => {
      textarea.focus();
      textarea.setSelectionRange(
        anchorStart,
        anchorStart + revisedText.length,
      );
    });
  }

  function handleInlineEditDrift() {
    toast('选区已变化，已取消');
  }

  async function discardAndReload() {
    setConflictRemoteContent(null);
    await loadFile();
    toast('已加载最新版本');
  }

  const saveFile = useCallback(async (force = false) => {
    if (!currentFile) {
      toast('未选择文件');
      return;
    }
    setSaving(true);
    try {
      const body: Record<string, unknown> = { path: currentFile, content };
      if (Object.keys(frontmatter).length > 0) {
        body.frontmatter = frontmatter;
      }
      if (!force && fileMtime !== null) {
        body.expected_mtime = fileMtime;
      }
      if (force) {
        body.force = true;
      }
      const res = await fetch('/api/file/save', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(body),
      });
      const data = await res.json();
      if (res.status === 409 && data.conflict) {
        setConflictRemoteContent(data.current_content);
        return;
      }
      if (data.success) {
        setOriginalContent(content);
        setOriginalFrontmatter(JSON.parse(JSON.stringify(frontmatter)));
        setFileMtime(data.mtime ?? null);
        setConflictRemoteContent(null);
        toast('保存成功');
      } else {
        toast('保存失败: ' + data.message);
      }
    } catch {
      toast('保存失败');
    } finally {
      setSaving(false);
    }
  }, [currentFile, content, frontmatter, fileMtime]);

  async function publishArticle() {
    if (!currentFile) {
      toast('未选择文件');
      return;
    }
    if (isPublished) {
      toast('文章已发布');
      return;
    }
    if (!confirm('确定要发布这篇文章吗？发布后将无法撤销草稿状态。')) return;
    setPublishing(true);
    try {
      const data = await post<{ success: boolean; message?: string; error?: string }>('/api/article/publish', { file_path: currentFile });
      if (data.success) {
        toast('发布成功');
        setIsPublished(true);
        await loadFile();
      } else {
        toast('发布失败: ' + (data.error || data.message || '未知错误'));
      }
    } catch (error) {
      toast('发布失败: ' + (error as Error).message);
    } finally {
      setPublishing(false);
    }
  }

  const checkPublishStatus = useCallback(async () => {
    if (!currentFile) return;
    try {
      const data = await get<{ status: { is_draft?: boolean } }>(`/api/article/status?file_path=${encodeURIComponent(currentFile)}`);
      setIsPublished(!data.status?.is_draft);
    } catch (error) {
      console.error('Failed to check publish status:', error);
    }
  }, [currentFile]);

  async function uploadImage(e: React.ChangeEvent<HTMLInputElement>) {
    const file = e.target.files?.[0];
    if (!file || !currentFile) return;
    const formData = new FormData();
    formData.append('file', file);
    formData.append('article_path', currentFile);
    try {
      const response = await fetch('/api/image/upload', { method: 'POST', body: formData });
      const data = await response.json();
      if (data.success) {
        toast('图片上传成功');
        await loadImages();
      } else {
        toast('上传失败: ' + data.message);
      }
    } catch {
      toast('上传失败');
    }
  }

  async function generateCoverImage() {
    if (!currentFile) {
      toast('未选择文件');
      return;
    }
    setGeneratingCover(true);
    try {
      const data = await post<{ success: boolean; url?: string; message?: string }>('/api/image/generate-cover', {
        article_path: currentFile,
        title: fmEdit.title || frontmatter.title || '',
        description: fmEdit.description || frontmatter.description || '',
        content,
      });
      if (data.success && data.url) {
        setFmEdit({ ...fmEdit, cover: data.url, image: data.url });
        setFrontmatter({ ...frontmatter, cover: data.url, image: data.url });
        toast('封面图片已生成');
        await loadImages();
      } else {
        toast('生成失败: ' + (data.message || '未知错误'));
      }
    } catch {
      toast('生成封面失败');
    } finally {
      setGeneratingCover(false);
    }
  }

  async function generateSpeech() {
    if (!currentFile) {
      toast('未选择文件');
      return;
    }
    if (!content.trim()) {
      toast('文章内容为空');
      return;
    }
    setGeneratingTts(true);
    setTtsProgress({ stage: 'starting', percent: 0, message: '' });
    try {
      const data = await generateArticleTTS(currentFile, {
        voice: ttsVoice || undefined,
        speed: ttsSpeed,
      });
      if (!data.success) {
        setGeneratingTts(false);
        setTtsProgress(null);
        toast('语音生成失败: ' + (data.message || '未知错误'));
      }
      // pending=true 时进度与结果由 Socket.IO 事件驱动
    } catch {
      setGeneratingTts(false);
      setTtsProgress(null);
      toast('语音生成请求失败');
    }
  }

  async function deleteSpeech() {
    if (!currentFile) return;
    if (!confirm('确定删除该文章的语音播报？')) return;
    try {
      const data = await deleteArticleTTS(currentFile);
      if (data.success) {
        setFrontmatter((prev) => {
          const next = { ...prev };
          delete next.audio;
          delete next.audio_duration_seconds;
          delete next.audio_format;
          return next;
        });
        setFmEdit((prev) => {
          const next = { ...prev };
          delete next.audio;
          return next;
        });
        // 后端已保存文件，刷新 fileMtime 避免下次手动保存触发假冲突
        if (data.mtime) setFileMtime(data.mtime);
        toast('已删除语音');
      } else {
        toast('删除失败: ' + (data.message || '未知错误'));
      }
    } catch {
      toast('删除语音失败');
    }
  }

  async function generateFrontmatterFromAI() {
    if (!currentFile || !content.trim()) {
      toast('文章内容为空');
      return;
    }
    setGeneratingFm(true);
    try {
      const data = await post<{ success: boolean; frontmatter?: Record<string, unknown>; message?: string }>('/api/frontmatter/generate', { content });
      if (data.success && data.frontmatter) {
        const fm = data.frontmatter;
        const newFmEdit = { ...fmEdit };
        if (fm.description && typeof fm.description === 'string') newFmEdit.description = fm.description;
        setFmEdit(newFmEdit);
        if (Array.isArray(fm.tags)) setFmTagsStr(fm.tags.join(', '));
        if (Array.isArray(fm.categories)) setFmCategoriesStr(fm.categories.join(', '));
        const newFm: Frontmatter = { ...frontmatter };
        if (typeof fm.description === 'string') newFm.description = fm.description;
        if (Array.isArray(fm.tags)) newFm.tags = fm.tags as string[];
        if (Array.isArray(fm.categories)) newFm.categories = fm.categories as string[];
        setFrontmatter(newFm);
        toast('Frontmatter 已生成，点击保存生效');
      } else {
        toast('生成失败: ' + (data.message || '未知错误'));
      }
    } catch (error) {
      console.error('Failed to generate frontmatter:', error);
      toast('生成 frontmatter 失败');
    } finally {
      setGeneratingFm(false);
    }
  }

  function copyImageUrl(url: string) {
    navigator.clipboard.writeText(url);
    toast('图片链接已复制');
  }

  // 把选中文章的引用插到光标处:有选中文本时包成 [文本](ref) 链接,
  // 否则插入裸 ref shortcode(Hugo 渲染为站内链接,反向链接也按此识别)
  const insertPost = useCallback((postItem: PalettePost) => {
    const textarea = textareaRef.current;
    if (!textarea) return;
    const ref = `{{< ref "${postItem.path}" >}}`;
    const start = textarea.selectionStart;
    const end = textarea.selectionEnd;
    const selectedText = content.substring(start, end);
    const insertion = selectedText ? `[${selectedText}](${ref})` : ref;
    const newContent = content.substring(0, start) + insertion + content.substring(end);
    setContent(newContent);
    requestAnimationFrame(() => {
      textarea.focus();
      textarea.setSelectionRange(start + insertion.length, start + insertion.length);
    });
  }, [content]);

  function handlePaste(e: React.ClipboardEvent) {
    const items = e.clipboardData.items;
    for (let i = 0; i < items.length; i++) {
      if (items[i].type.indexOf('image') !== -1) {
        e.preventDefault();
        const blob = items[i].getAsFile();
        if (blob && currentFile) {
          const cursorPos = textareaRef.current?.selectionStart ?? -1;
          const formData = new FormData();
          formData.append('file', blob);
          formData.append('article_path', currentFile);
          fetch('/api/image/upload', { method: 'POST', body: formData })
            .then((r) => r.json())
            .then((data) => {
              if (data.success) {
                const url = data.url || data.image_url;
                const insertion = `![图片](${url})`;
                setContent((prev) => {
                  const pos = cursorPos >= 0 ? cursorPos : prev.length;
                  return prev.substring(0, pos) + insertion + prev.substring(pos);
                });
                loadImages();
              }
            })
            .catch(console.error);
        }
        return;
      }
    }
  }

  const loadFile = useCallback(async () => {
    if (!currentFile) return;
    // 切换文件时复位选区辅助状态（中止在途请求、清空撤销栈）
    setAssistSelection(null);
    setAssistOpen(false);
    undoStackRef.current = [];
    setUndoCount(0);
    lastAssistKeyRef.current = null;
    resetAssist();
    setLoading(true);
    try {
      const data = await post<FileData & { success: boolean; message?: string; mtime?: number }>('/api/file/read-with-frontmatter', { path: currentFile });
      if (data.success) {
        setContent(data.content || '');
        setOriginalContent(data.content || '');
        setFileMtime(data.mtime ?? null);
        const fm = (data.frontmatter || {}) as Frontmatter;
        setFrontmatter(fm);
        setOriginalFrontmatter(JSON.parse(JSON.stringify(fm)));
        syncFmEdit(fm);
        await checkPublishStatus();
      } else {
        const fallback = await post<FileData & { success: boolean; mtime?: number }>('/api/file/read', { path: currentFile });
        if (fallback.success) {
          setContent(fallback.content || '');
          setOriginalContent(fallback.content || '');
          setFileMtime(fallback.mtime ?? null);
          setFrontmatter({});
          setOriginalFrontmatter({});
          await checkPublishStatus();
        } else {
          toast('加载文件失败');
        }
      }
    } catch {
      toast('加载文件失败');
    } finally {
      setLoading(false);
    }
  }, [currentFile, checkPublishStatus, resetAssist]);

  // Keep callback refs current without writing during render.
  useEffect(() => {
    saveFileRef.current = saveFile;
    insertMarkdownRef.current = insertMarkdown;
    insertPostRef.current = insertPost;
  }, [saveFile, insertMarkdown, insertPost]);

  // 编辑页挂载期间,把插入回调登记给全局 ⌘K 面板(经 ref 转发,注册引用稳定)
  useEffect(() => {
    if (!currentFile) return;
    setInsertHandler({ insert: (post) => insertPostRef.current(post) });
    return () => setInsertHandler(null);
  }, [currentFile, setInsertHandler]);

  useEffect(() => {
    (async () => {
      if (currentFile) {
        await loadFile();
        await loadImages();
        await loadBacklinks();
      }
    })();
  }, [currentFile, loadFile, loadImages, loadBacklinks]);

  // audioUrl 直接派生自 frontmatter.audio（见上方 const audioUrl），无需 effect 同步

  // 查询 TTS 能力是否可用（控制按钮显隐）
  useEffect(() => {
    let cancelled = false;
    (async () => {
      try {
        const st = await getTTSStatus();
        if (cancelled) return;
        setTtsAvailable(st.available);
        setTtsVoices(st.voices || []);
      } catch {
        if (!cancelled) setTtsAvailable(false);
      }
    })();
    return () => { cancelled = true; };
  }, []);

  // 监听 TTS Socket.IO 进度/结果事件
  useEffect(() => {
    const socket = eventsRef.current;
    if (!socket) return;
    const onProgress = (d: { stage?: string; percent?: number; message?: string }) => {
      setTtsProgress({ stage: d.stage || '', percent: d.percent ?? 0, message: d.message || '' });
    };
    const onDone = (d: { url?: string; duration_seconds?: number; format?: string; mtime?: number }) => {
      setGeneratingTts(false);
      setTtsProgress(null);
      if (d.url) {
        const url = d.url;
        const fmt = d.format || '';
        // 持久化后端已写入的全部音频字段，避免下次保存把它们丢掉
        //（audioUrl 由 frontmatter.audio 派生，无需单独 setAudioUrl）
        setFrontmatter((prev) => ({
          ...prev,
          audio: url,
          audio_duration_seconds: d.duration_seconds,
          audio_format: fmt,
        }));
        setFmEdit((prev) => ({
          ...prev,
          audio: url,
          audio_duration_seconds: d.duration_seconds ? String(d.duration_seconds) : '',
          audio_format: fmt,
        }));
        // 后端已保存文件，刷新 fileMtime 避免下次手动保存触发假冲突
        if (d.mtime) setFileMtime(d.mtime);
        toast('语音播报已生成');
      }
    };
    const onFailed = (d: { message?: string }) => {
      setGeneratingTts(false);
      setTtsProgress(null);
      toast('语音生成失败: ' + (d.message || '未知错误'));
    };
    const onConflict = (d: { message?: string }) => {
      setGeneratingTts(false);
      setTtsProgress(null);
      toast(d.message || '文章已被修改，请保存后重试');
    };
    socket.on('tts.progress', onProgress);
    socket.on('tts.done', onDone);
    socket.on('tts.failed', onFailed);
    socket.on('tts.conflict', onConflict);
    return () => {
      socket.off('tts.progress', onProgress);
      socket.off('tts.done', onDone);
      socket.off('tts.failed', onFailed);
      socket.off('tts.conflict', onConflict);
    };
  }, [eventsRef]);

  useEffect(() => {
    (async () => {
      await updatePreview();
    })();
  }, [content, currentFile, updatePreview]);

  // Render ```mermaid blocks inside the preview pane. Debounced because the
  // effect fires on every keystroke (the whole `preview` HTML string changes)
  // and mermaid.run() is not cancellable mid-flight; without debouncing, rapid
  // typing would queue redundant renders that land on detached DOM nodes.
  //
  // Two robustness measures, both learned the hard way:
  //   1. Parse errors are caught via `api.parse()` and rendered as a visible
  //      error <pre>. Relying on mermaid.run()'s built-in error graphic is
  //      unreliable — its DOM-mutation-on-throw depends on singleton state.
  //   2. The preview div is memoised (see previewEl below) so unrelated state
  //      changes (images, backlinks, loading) don't make React reconcile
  //      dangerouslySetInnerHTML and detach the node mermaid just mutated —
  //      which would silently discard the rendered diagram or error block.
  //   3. mermaid measures via getBBox, which returns 0 (Chrome) or throws
  //      (Firefox) inside a display:none container. Skip hidden panes and
  //      re-run when they become visible again (previewCollapsed / mobilePane
  //      are in the deps). Original source is kept in a WeakMap so re-running
  //      on an already-rendered node restores the code instead of parsing the
  //      SVG text. This also fixes the pre-existing narrow-screen tab case.
  useEffect(() => {
    const root = previewRef.current;
    // offsetParent === null ⇔ 自身或祖先 display:none（预览收起 / 窄屏在编辑页签）
    if (!root || root.offsetParent === null) return;
    const nodes = Array.from(root.querySelectorAll<HTMLDivElement>('.mermaid'));
    if (nodes.length === 0) return;
    // 先登记源码：200ms 后 mermaid 随时可能改写节点内容
    for (const node of nodes) mermaidSourceCache.remember(node);
    // 若定时器已触发、api.run() 进行中才收起预览，仍可能有一次渲染落在隐藏
    // 节点上；异常被 catch，最多浪费一次布局测量，属可接受的边缘情况。
    let cancelled = false;
    const timer = window.setTimeout(() => {
      loadMermaid()
        .then(async (api) => {
          if (cancelled) return;
          await Promise.all(nodes.map(async (node) => {
            // 定时器已触发、但期间又收起/展开时，旧的一轮不该再改写同一节点
            if (cancelled) return;
            // 节点可能留着上一次渲染的 SVG / 错误块，先还原成源码
            const code = mermaidSourceCache.restore(node);
            try {
              await api.parse(code);
            } catch (err) {
              const msg = err instanceof Error ? err.message : String(err);
              node.innerHTML =
                `<pre class="mermaid-error" style="margin:0;padding:8px;border:1px solid #fca5a5;background:#fef2f2;color:#991b1b;border-radius:6px;font-family:Monaco,Menlo,Consolas,monospace;font-size:0.85em;white-space:pre-wrap;word-break:break-word">Mermaid 语法错误:\n${escapeHtml(msg)}</pre>`;
              return;
            }
            try {
              await api.run({ nodes: [node] });
            } catch {
              // parse() passed but run() still failed (e.g. layout error);
              // rare. Leave the raw source rather than masking.
            }
          }));
        })
        .catch(() => {
          // Mermaid failed to load (e.g. offline); leave the raw diagram text.
        });
    }, 200);
    return () => {
      cancelled = true;
      if (timer !== undefined) window.clearTimeout(timer);
    };
  }, [preview, previewCollapsed, mobilePane]);
  // Memoise the preview element so unrelated Editor state changes (images,
  // backlinks, loading, frontmatter drawer, …) do NOT recreate the React
  // element. When the element reference is stable, React bails out of
  // reconciling this subtree and leaves the mermaid-mutated DOM intact.
  // Without this, any sibling state change makes React re-apply
  // dangerouslySetInnerHTML and detach the .mermaid node mermaid just drew
  // into — the diagram (or its error block) vanishes, leaving raw source.
  const previewEl = useMemo(
    () => <div ref={previewRef} className="markdown-body" dangerouslySetInnerHTML={{ __html: preview }} />,
    [preview],
  );

  // 收起时用 CSS 隐藏而不是卸载：mermaid 直接改写 preview 里的 DOM，卸载会
  // 丢掉已渲染的图表，且 preview 不变时渲染 effect 不会重新触发。
  const { editor: editorPaneDisplay, preview: previewPaneDisplay } =
    getPaneDisplayClasses(previewCollapsed, mobilePane);

  if (!currentFile) {
    return (
      <div className="rounded-[10px] border border-[#e4e4e7] bg-white p-12 text-center">
        <FileCode className="w-16 h-16 text-[#9ca3a8] mx-auto mb-4" />
        <h3 className="text-lg font-medium text-[#3f3f46] mb-2">未选择文件</h3>
        <p className="text-[#52525b] mb-4">请从文章列表中选择一个文件进行编辑</p>
        <Link to="/posts" className="btn btn-primary">
          浏览文章
        </Link>
      </div>
    );
  }

  return (
    <div className="relative">
      {/* 工具栏 */}
      <div className="rounded-[10px] border border-[#e4e4e7] bg-white p-4 mb-4">
        <div className="flex items-center justify-between mb-4 flex-wrap gap-2">
          <div className="flex min-w-0 items-center">
            <div className="min-w-0">
              <label className="text-sm font-medium text-[#3f3f46]">当前文件:</label>
              <span className="ml-2 break-all text-[#52525b] font-mono text-sm">{currentFile}</span>
            </div>
          </div>
          <div className="flex flex-wrap items-center gap-1">
            <button onClick={() => setShowFrontmatterDrawer(true)} title="Frontmatter" className="p-2 border border-[#e4e4e7] text-[#3f3f46] rounded-lg hover:bg-[#f4f4f5] transition-colors">
              <FileCode className="w-5 h-5" />
            </button>
            <button onClick={() => setShowBacklinks(!showBacklinks)} title="反向链接" className="relative p-2 border border-[#e4e4e7] text-[#3f3f46] rounded-lg hover:bg-[#f4f4f5] transition-colors">
              <ArrowLeftRight className="w-5 h-5" />
              {backlinks.length > 0 && (
                <span className="absolute -top-1 -right-1 bg-blue-100 text-blue-800 text-[10px] font-semibold w-4 h-4 flex items-center justify-center rounded-full">{backlinks.length}</span>
              )}
            </button>
            <button onClick={() => setShowImageManager(!showImageManager)} title="图片管理" className="p-2 border border-[#e4e4e7] text-[#3f3f46] rounded-lg hover:bg-[#f4f4f5] transition-colors">
              <Image className="w-5 h-5" />
            </button>
            {/* ≥640px:AI 操作平铺;窄屏收进下方 AI 菜单 */}
            <button onClick={generateCoverImage} disabled={generatingCover || !currentFile} title={generatingCover ? '生成中...' : 'AI 生成封面'} className="p-2 border border-purple-400 text-purple-700 rounded-lg hover:bg-purple-50 transition-colors disabled:opacity-50 disabled:cursor-not-allowed max-[639px]:hidden">
              <Sparkles className="w-5 h-5" />
            </button>
            <button onClick={generateFrontmatterFromAI} disabled={generatingFm || !currentFile} title={generatingFm ? '生成中...' : 'AI 生成 Frontmatter'} className="p-2 border border-amber-400 text-amber-700 rounded-lg hover:bg-amber-50 transition-colors disabled:opacity-50 disabled:cursor-not-allowed max-[639px]:hidden">
              <Wand2 className="w-5 h-5" />
            </button>
            {ttsAvailable && (
              <button onClick={generateSpeech} disabled={generatingTts || !currentFile} title={generatingTts ? '生成语音中...' : '生成语音播报'} className="p-2 border border-emerald-400 text-emerald-700 rounded-lg hover:bg-emerald-50 transition-colors disabled:opacity-50 disabled:cursor-not-allowed max-[639px]:hidden">
                <Headphones className="w-5 h-5" />
              </button>
            )}
            <div className="relative max-[639px]:block hidden">
              <button
                onClick={() => setAiMenuOpen((v) => !v)}
                aria-expanded={aiMenuOpen}
                aria-haspopup="menu"
                title="AI 操作"
                className="p-2 border border-[#e4e4e7] text-[#3f3f46] rounded-lg hover:bg-[#f4f4f5] transition-colors"
              >
                <Sparkles className="w-5 h-5" />
              </button>
              {aiMenuOpen && (
                <>
                  <div className="fixed inset-0 z-20" onClick={() => setAiMenuOpen(false)} aria-hidden="true" />
                  <div role="menu" className="absolute right-0 top-full mt-1.5 z-30 w-44 rounded-lg border border-[#e4e4e7] bg-white py-1 shadow-xl">
                    <button
                      role="menuitem"
                      onClick={() => { setAiMenuOpen(false); generateCoverImage(); }}
                      disabled={generatingCover || !currentFile}
                      className="flex w-full cursor-pointer items-center gap-2 border-0 bg-transparent px-3 py-2.5 text-left text-[13.5px] text-purple-700 hover:bg-purple-50 disabled:cursor-not-allowed disabled:opacity-50"
                    >
                      <Sparkles className="h-4 w-4 flex-none" />
                      {generatingCover ? '封面生成中…' : 'AI 生成封面'}
                    </button>
                    <button
                      role="menuitem"
                      onClick={() => { setAiMenuOpen(false); generateFrontmatterFromAI(); }}
                      disabled={generatingFm || !currentFile}
                      className="flex w-full cursor-pointer items-center gap-2 border-0 bg-transparent px-3 py-2.5 text-left text-[13.5px] text-amber-700 hover:bg-amber-50 disabled:cursor-not-allowed disabled:opacity-50"
                    >
                      <Wand2 className="h-4 w-4 flex-none" />
                      {generatingFm ? 'Frontmatter 生成中…' : 'AI 生成 Frontmatter'}
                    </button>
                    {ttsAvailable && (
                      <button
                        role="menuitem"
                        onClick={() => { setAiMenuOpen(false); generateSpeech(); }}
                        disabled={generatingTts || !currentFile}
                        className="flex w-full cursor-pointer items-center gap-2 border-0 bg-transparent px-3 py-2.5 text-left text-[13.5px] text-emerald-700 hover:bg-emerald-50 disabled:cursor-not-allowed disabled:opacity-50"
                      >
                        <Headphones className="h-4 w-4 flex-none" />
                        {generatingTts ? '语音生成中…' : '生成语音播报'}
                      </button>
                    )}
                  </div>
                </>
              )}
            </div>
            <span className="border-l border-[#d4d4d8] mx-1 h-6" />
            <button onClick={() => saveFile()} disabled={saving || !hasChanges} title={saving ? '保存中...' : hasChanges ? '保存 (Ctrl+S)' : '已保存'} className="p-2 bg-zinc-900 text-white rounded-lg hover:bg-[#2e2e33] transition-colors disabled:opacity-50 disabled:cursor-not-allowed">
              <Save className="w-5 h-5" />
            </button>
            <button onClick={publishArticle} disabled={publishing || !currentFile || isPublished} title={publishing ? '发布中...' : isPublished ? '已发布' : '发布'} className={`p-2 text-white rounded-lg transition-colors disabled:opacity-50 disabled:cursor-not-allowed ${isPublished ? 'bg-[#9ca3a8] cursor-not-allowed' : 'bg-zinc-900 hover:bg-[#2e2e33]'}`}>
              <Upload className="w-5 h-5" />
            </button>
          </div>
        </div>

        {(generatingCover || generatingFm) && (
          <div className="rounded-[10px] border border-[#e4e4e7] bg-white p-3 mb-4">
            <div className="flex items-center gap-3">
              <div className="w-full bg-[#ebebeb] rounded-full h-2 overflow-hidden">
                <div className={`h-2 rounded-full animate-progress ${generatingCover ? 'bg-purple-500' : 'bg-amber-500'}`} style={{ width: '100%' }} />
              </div>
              <span className="text-sm text-[#52525b] whitespace-nowrap">{generatingCover ? 'AI 生成封面中...' : 'AI 生成 Frontmatter 中...'}</span>
            </div>
          </div>
        )}

        {/* TTS 语音播报参数面板 + 进度 */}
        {ttsAvailable && (
          <div className="rounded-[10px] border border-[#e4e4e7] bg-white p-3 mb-4">
            <div className="flex items-center gap-3 flex-wrap">
              <span className="text-sm font-medium text-[#3f3f46]">语音播报</span>
              {ttsVoices.length > 0 && (
                <select value={ttsVoice} onChange={(e) => setTtsVoice(e.target.value)} className="px-2 py-1 border border-[#e4e4e7] rounded-lg text-sm" disabled={generatingTts}>
                  {ttsVoices.map((v) => (<option key={v} value={v}>{v}</option>))}
                </select>
              )}
              <label className="flex items-center gap-2 text-sm text-[#52525b]">
                语速
                <input type="range" min={0.5} max={2} step={0.1} value={ttsSpeed} onChange={(e) => setTtsSpeed(parseFloat(e.target.value))} disabled={generatingTts} className="w-28" />
                <span className="font-mono w-8">{ttsSpeed.toFixed(1)}</span>
              </label>
              <button onClick={generateSpeech} disabled={generatingTts || !currentFile} className="btn btn-primary">
                {audioUrl ? '重新生成' : '生成语音'}
              </button>
              {audioUrl && !generatingTts && (
                <button onClick={deleteSpeech} className="btn btn-ghost">删除</button>
              )}
            </div>
            {generatingTts && (
              <div className="flex items-center gap-3 mt-3">
                <div className="w-full bg-[#ebebeb] rounded-full h-2 overflow-hidden">
                  <div className="h-2 rounded-full bg-emerald-500 transition-all" style={{ width: `${Math.min(100, ttsProgress?.percent || 0)}%` }} />
                </div>
                <span className="text-sm text-[#52525b] whitespace-nowrap">{ttsProgress?.message || ttsProgress?.stage || '生成中...'}</span>
              </div>
            )}
            {audioUrl && !generatingTts && (
              <audio controls src={audioUrl} className="w-full mt-3" />
            )}
          </div>
        )}

        {showImageManager && (
          <div className="border-t pt-4">
            <div className="flex items-center justify-between mb-4">
              <h3 className="font-semibold text-zinc-900">图片管理</h3>
              <label className="btn btn-primary cursor-pointer">
                <input type="file" onChange={uploadImage} accept="image/*" className="hidden" />
                上传图片
              </label>
            </div>
            <div className="grid grid-cols-2 gap-4 sm:grid-cols-3 lg:grid-cols-4">
              {images.map((image) => {
                const isRemoteUrl = image.url.startsWith('http://') || image.url.startsWith('https://');
                const articleDir = currentFile.replace(/[^/]+$/, '');
                const imgSrc = isRemoteUrl ? image.url : `/content/${articleDir}${image.url}`;
                return (
                  <div key={image.name} className="relative group">
                    <img src={imgSrc} alt={image.name} className="w-full h-32 object-cover rounded border border-[#e4e4e7]" />
                    <div className="absolute inset-0 bg-black/50 opacity-0 group-hover:opacity-100 transition-opacity rounded flex items-center justify-center z-10">
                      <button onClick={() => copyImageUrl(image.url)} className="btn btn-primary btn-sm shadow-lg">
                        复制链接
                      </button>
                    </div>
                    <div className="mt-1 text-xs text-[#52525b] truncate">{image.name}</div>
                  </div>
                );
              })}
            </div>
            {images.length === 0 && <p className="text-[#52525b] text-center py-8">暂无图片，点击"上传图片"开始上传</p>}
          </div>
        )}
      </div>

      {/* Markdown 工具栏:窄屏单行横向滚动,避免换行挤压编辑区 */}
      <div className="rounded-[10px] border border-[#e4e4e7] bg-white p-3 mb-4">
        <div className="flex flex-wrap gap-2 max-lg:flex-nowrap max-lg:overflow-x-auto max-lg:pb-1">
          <button onClick={() => insertMarkdown('bold')} className="toolbar-btn" title="加粗 (Ctrl+B)">
            <Bold className="w-4 h-4" />
          </button>
          <button onClick={() => insertMarkdown('italic')} className="toolbar-btn" title="斜体 (Ctrl+I)">
            <Italic className="w-4 h-4" />
          </button>
          <button onClick={() => insertMarkdown('heading')} className="toolbar-btn" title="标题">
            <Heading className="w-4 h-4" />
          </button>
          <span className="border-l border-[#d4d4d8] mx-1 flex-none" />
          <button onClick={() => insertMarkdown('link')} className="toolbar-btn" title="链接">
            <Link2 className="w-4 h-4" />
          </button>
          <button onClick={openRefPalette} className="toolbar-btn" title="文章引用 (⌘K 搜索插入)">
            <ArrowLeftRight className="w-4 h-4" />
          </button>
          <button onClick={() => insertMarkdown('image')} className="toolbar-btn" title="图片">
            <Image className="w-4 h-4" />
          </button>
          <span className="border-l border-[#d4d4d8] mx-1 flex-none" />
          <button onClick={() => insertMarkdown('ul')} className="toolbar-btn" title="无序列表">
            <List className="w-4 h-4" />
          </button>
          <button onClick={() => insertMarkdown('ol')} className="toolbar-btn" title="有序列表">
            <ListOrdered className="w-4 h-4" />
          </button>
          <button onClick={() => insertMarkdown('quote')} className="toolbar-btn" title="引用">
            <Quote className="w-4 h-4" />
          </button>
          <button onClick={() => insertMarkdown('code')} className="toolbar-btn" title="代码">
            <Code className="w-4 h-4" />
          </button>
          <button onClick={() => insertMarkdown('table')} className="toolbar-btn" title="表格">
            <Table className="w-4 h-4" />
          </button>
          <span className="border-l border-stone-300 mx-1" />
          <button
            onClick={toggleAssistPanel}
            title={assistOpen ? '收起选区辅助面板' : '选区 AI 辅助（选中文字自动生成翻译/润色/评价）'}
            className={`toolbar-btn ${assistOpen ? 'text-blue-600' : ''}`}
          >
            <PanelRight className="w-4 h-4" />
          </button>
        </div>
      </div>

      {/* 编辑器和预览:<lg 单栏页签切换,lg+ 双栏并锁定视口高度；预览栏可收起 */}
      <div className="rounded-[10px] border border-[#e4e4e7] bg-white p-4">
        {!previewCollapsed && (
          <div
            className="mb-3 grid grid-cols-2 gap-1 rounded-lg bg-[#f4f4f5] p-1 lg:hidden"
            role="tablist"
            aria-label="编辑区视图切换"
          >
            <button
              type="button"
              role="tab"
              aria-selected={mobilePane === 'edit'}
              onClick={() => setMobilePane('edit')}
              className={`h-10 cursor-pointer rounded-md text-sm font-medium transition-colors ${
                mobilePane === 'edit' ? 'bg-white text-zinc-900 shadow-sm' : 'text-[#52525b]'
              }`}
            >
              编辑
            </button>
            <button
              type="button"
              role="tab"
              aria-selected={mobilePane === 'preview'}
              onClick={() => setMobilePane('preview')}
              className={`h-10 cursor-pointer rounded-md text-sm font-medium transition-colors ${
                mobilePane === 'preview' ? 'bg-white text-zinc-900 shadow-sm' : 'text-[#52525b]'
              }`}
            >
              预览
            </button>
          </div>
        )}
        <div className={`grid grid-cols-1 gap-4 lg:h-[calc(100vh-380px)] lg:min-h-[500px] ${previewCollapsed ? '' : 'lg:grid-cols-2'}`}>
          <div className={`min-h-0 flex-col ${editorPaneDisplay}`}>
            <div className="flex items-center justify-between gap-2 mb-2">
              <div className="text-sm font-medium text-[#3f3f46]">编辑器</div>
              {previewCollapsed && (
                <button
                  type="button"
                  onClick={togglePreview}
                  aria-controls="editor-preview-pane"
                  aria-expanded={false}
                  title="展开预览"
                  className="inline-flex items-center gap-1 rounded-md px-2 py-1 text-xs font-medium text-[#52525b] transition-colors hover:bg-[#f4f4f5] hover:text-zinc-900"
                >
                  <PanelRightOpen className="w-4 h-4" />
                  展开预览
                </button>
              )}
            </div>
            <textarea
              ref={textareaRef}
              value={content}
              onChange={(e) => setContent(e.target.value)}
              onPaste={handlePaste}
              placeholder="在此输入 Markdown 内容..."
              className="h-[58vh] w-full font-mono text-sm p-4 border border-[#e4e4e7] rounded-lg bg-white resize-none focus:ring-2 focus:ring-[#d4d4d8] focus:border-transparent outline-none lg:h-auto lg:flex-1"
              style={{ lineHeight: 1.6 }}
            />
            <InlineEditOverlay
              textareaRef={textareaRef}
              content={content}
              onAccept={applyInlineEdit}
              onDrift={handleInlineEditDrift}
            />
          </div>
          <div id="editor-preview-pane" className={`min-h-0 flex-col ${previewPaneDisplay}`}>
            <div className="flex items-center justify-between gap-2 mb-2">
              <div className="text-sm font-medium text-[#3f3f46]">预览</div>
              <button
                type="button"
                onClick={togglePreview}
                aria-controls="editor-preview-pane"
                aria-expanded
                title="收起预览，编辑器占满整行"
                className="inline-flex items-center gap-1 rounded-md px-2 py-1 text-xs font-medium text-[#52525b] transition-colors hover:bg-[#f4f4f5] hover:text-zinc-900"
              >
                <PanelRightClose className="w-4 h-4" />
                收起
              </button>
            </div>
            <div className="h-[58vh] overflow-y-auto p-4 border border-[#e4e4e7] rounded-lg bg-white lg:h-auto lg:flex-1">
              {previewEl}
            </div>
          </div>
        </div>
      </div>

      {/* Frontmatter 抽屉 */}
      {showFrontmatterDrawer && (
        <>
          <div className="fixed inset-0 bg-black/30 z-[55]" onClick={() => setShowFrontmatterDrawer(false)} />
          <div className="fixed top-0 right-0 w-[420px] max-w-[90vw] h-screen bg-white shadow-xl z-[60] overflow-y-auto flex flex-col">
            <div className="flex items-center justify-between p-4 border-b">
              <h3 className="text-lg font-medium text-zinc-900">Frontmatter</h3>
              <button onClick={() => setShowFrontmatterDrawer(false)} className="text-[#9ca3a8] hover:text-zinc-900">
                <X className="w-6 h-6" />
              </button>
            </div>
            <div className="flex-1 overflow-y-auto p-4 space-y-4">
              {(fmEdit.cover || fmEdit.image) && (
                <div className="relative rounded-lg overflow-hidden border border-[#e4e4e7]">
                  <img
                    src={`/content/${currentFile.replace(/[^/]+$/, '')}${fmEdit.image || fmEdit.cover}`}
                    alt="封面图片"
                    className="w-full h-40 object-cover"
                  />
                  <button
                    onClick={() => {
                      const url = fmEdit.image || fmEdit.cover || '';
                      navigator.clipboard.writeText(url);
                    }}
                    className="absolute bottom-2 right-2 btn btn-sm btn-primary"
                  >
                    复制路径
                  </button>
                </div>
              )}
              <div>
                <label className="block text-sm font-medium text-[#3f3f46] mb-1">title</label>
                <input type="text" value={fmEdit.title || ''} onChange={(e) => setFmEdit({ ...fmEdit, title: e.target.value })} placeholder="文章标题" className="w-full px-3 py-2 border border-[#e4e4e7] rounded-lg text-sm focus:ring-2 focus:ring-[#d4d4d8]" />
              </div>
              <div>
                <label className="block text-sm font-medium text-[#3f3f46] mb-1">date</label>
                <input
                  type="datetime-local"
                  value={fmDateLocal}
                  onChange={(e) => {
                    setFmDateLocal(e.target.value);
                    setFmEdit({ ...fmEdit, date: e.target.value ? e.target.value.replace('T', ' ') + ':00+08:00' : '' });
                  }}
                  className="w-full px-3 py-2 border border-[#e4e4e7] rounded-lg text-sm focus:ring-2 focus:ring-[#d4d4d8]"
                />
              </div>
              <div>
                <label className="block text-sm font-medium text-[#3f3f46] mb-1">draft</label>
                <select value={fmEdit.draft || 'true'} onChange={(e) => setFmEdit({ ...fmEdit, draft: e.target.value })} className="w-full px-3 py-2 border border-[#e4e4e7] rounded-lg text-sm focus:ring-2 focus:ring-[#d4d4d8]">
                  <option value="true">true (草稿)</option>
                  <option value="false">false (已发布)</option>
                </select>
              </div>
              <div>
                <label className="block text-sm font-medium text-[#3f3f46] mb-1">tags (逗号分隔)</label>
                <input type="text" value={fmTagsStr} onChange={(e) => setFmTagsStr(e.target.value)} placeholder="tag1, tag2" className="w-full px-3 py-2 border border-[#e4e4e7] rounded-lg text-sm focus:ring-2 focus:ring-[#d4d4d8]" />
              </div>
              <div>
                <label className="block text-sm font-medium text-[#3f3f46] mb-1">categories (逗号分隔)</label>
                <input
                  type="text"
                  list={allowedCategories.length > 0 ? 'category-whitelist-options' : undefined}
                  value={fmCategoriesStr}
                  onChange={(e) => setFmCategoriesStr(e.target.value)}
                  placeholder={allowedCategories.length > 0 ? allowedCategories.join(', ') : 'cat1, cat2'}
                  className="w-full px-3 py-2 border border-[#e4e4e7] rounded-lg text-sm focus:ring-2 focus:ring-[#d4d4d8]"
                />
                {allowedCategories.length > 0 && (
                  <>
                    <datalist id="category-whitelist-options">
                      {allowedCategories.map((cat) => <option key={cat} value={cat} />)}
                    </datalist>
                    <p className="mt-1 text-xs text-[#52525b]">可选分类：{allowedCategories.join('、')}</p>
                    {findInvalidCategories(parseCategoryInput(fmCategoriesStr), allowedCategories).length > 0 && (
                      <p className="mt-1 text-xs text-red-600">
                        以下分类不在白名单内（保存/发布会被拒绝）：{findInvalidCategories(parseCategoryInput(fmCategoriesStr), allowedCategories).join('、')}
                      </p>
                    )}
                  </>
                )}
              </div>
              <div>
                <label className="block text-sm font-medium text-[#3f3f46] mb-1">cover</label>
                <input type="text" value={fmEdit.cover || ''} onChange={(e) => setFmEdit({ ...fmEdit, cover: e.target.value })} placeholder="封面图片路径" className="w-full px-3 py-2 border border-[#e4e4e7] rounded-lg text-sm focus:ring-2 focus:ring-[#d4d4d8]" />
              </div>
              <div>
                <label className="block text-sm font-medium text-[#3f3f46] mb-1">image</label>
                <input type="text" value={fmEdit.image || ''} onChange={(e) => setFmEdit({ ...fmEdit, image: e.target.value })} placeholder="封面图片路径 (Hugo theme)" className="w-full px-3 py-2 border border-[#e4e4e7] rounded-lg text-sm focus:ring-2 focus:ring-[#d4d4d8]" />
              </div>
              <div>
                <label className="block text-sm font-medium text-[#3f3f46] mb-1">description</label>
                <input type="text" value={fmEdit.description || ''} onChange={(e) => setFmEdit({ ...fmEdit, description: e.target.value })} placeholder="文章描述" className="w-full px-3 py-2 border border-[#e4e4e7] rounded-lg text-sm focus:ring-2 focus:ring-[#d4d4d8]" />
              </div>
              <div className="border-t pt-4">
                <div className="flex items-center justify-between mb-2">
                  <label className="text-sm font-semibold text-[#52525b]">其他字段</label>
                  <button onClick={() => setFmExtraFields([...fmExtraFields, { key: '', value: '' }])} className="btn btn-ghost btn-sm">+ 添加字段</button>
                </div>
                {fmExtraFields.map((field, i) => (
                  <div key={i} className="flex items-center space-x-2 mb-2">
                    <input type="text" value={field.key} onChange={(e) => {
                      const next = [...fmExtraFields];
                      next[i].key = e.target.value;
                      setFmExtraFields(next);
                    }} placeholder="key" className="w-1/3 px-2 py-1 border rounded text-sm" />
                    <input type="text" value={field.value} onChange={(e) => {
                      const next = [...fmExtraFields];
                      next[i].value = e.target.value;
                      setFmExtraFields(next);
                    }} placeholder="value" className="flex-1 px-2 py-1 border rounded text-sm" />
                    <button onClick={() => setFmExtraFields(fmExtraFields.filter((_, idx) => idx !== i))} className="text-red-400 hover:text-red-600">
                      <X className="w-4 h-4" />
                    </button>
                  </div>
                ))}
              </div>
            </div>
            <div className="p-4 border-t flex justify-end space-x-2">
              <button onClick={() => setShowFrontmatterDrawer(false)} className="btn btn-ghost">取消</button>
              <button onClick={applyFrontmatter} className="btn btn-primary">应用</button>
            </div>
          </div>
        </>
      )}

      {/* 反向链接面板 */}
      {showBacklinks && (
        <>
          <div className="fixed inset-0 bg-black/30 z-[55]" onClick={() => setShowBacklinks(false)} />
          <div className="fixed top-0 right-0 w-[380px] max-w-[90vw] h-screen bg-white shadow-xl z-[60] overflow-y-auto flex flex-col">
            <div className="flex items-center justify-between p-4 border-b">
              <h3 className="text-lg font-medium text-zinc-900">反向链接</h3>
              <button onClick={() => setShowBacklinks(false)} className="text-[#9ca3a8] hover:text-zinc-900">
                <X className="w-6 h-6" />
              </button>
            </div>
            {backlinks.length === 0 && <div className="p-4 text-sm text-[#52525b]">暂无其他文章引用本文</div>}
            {backlinks.map((bl) => (
              <Link key={bl.path} to={`/editor/${bl.path}`} target="_blank" className="block p-4 border-b border-[#e4e4e7] hover:bg-[#f4f4f5] transition-colors">
                <div className="font-medium text-zinc-900">{bl.title || '(无标题)'}</div>
                <div className="text-xs text-[#9ca3a8]">{bl.path}</div>
                {bl.context && <div className="text-xs text-[#52525b] bg-[#f4f4f5] p-2 rounded mt-2">{bl.context}</div>}
              </Link>
            ))}
          </div>
        </>
      )}

      {/* 选区 AI 辅助面板 */}
      <AssistPanel
        open={assistOpen}
        selection={assistSelection}
        tasks={assistTasks}
        content={content}
        onRetry={(t) => retryAssist(t, content)}
        onRegenerate={() => regenerateAssist(content)}
        onClose={closeAssistPanel}
        onApplyReplacement={applyAssistReplacement}
        undoCount={undoCount}
        onUndo={undoAssistApply}
        taskConfig={assistTaskConfig}
        onToggleTask={toggleAssistTask}
      />

      {/* 加载状态 */}
      {loading && (
        <div className="fixed inset-0 bg-black/50 flex items-center justify-center z-50">
          <div className="bg-white rounded-lg p-8 text-center">
            <div className="inline-block animate-spin rounded-full h-12 w-12 border-b-2 border-blue-600 mb-4" />
            <p className="text-[#3f3f46]">加载中...</p>
          </div>
        </div>
      )}

      {/* 冲突对话框 */}
      {conflictRemoteContent !== null && (
        <ConflictModal
          localContent={content}
          remoteContent={conflictRemoteContent}
          onSaveForce={() => saveFile(true)}
          onDiscard={discardAndReload}
          onClose={() => setConflictRemoteContent(null)}
        />
      )}
    </div>
  );
}
