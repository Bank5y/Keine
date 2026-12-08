import { seenBy } from '@/lib/dialogue';
import { fileBaseName, type DialogueNode, type TurnFile } from '@/lib/explorations';

export type PreviewKind = 'html' | 'svg' | 'text';

// previewKind classifies a virtual workspace file path by its extension so
// HTML/SVG artifacts render in the sandboxed iframe while other files default
// to source view.
export function previewKind(path: string): PreviewKind {
  const base = fileBaseName(path.trim());
  const dot = base.lastIndexOf('.');
  if (dot <= 0) return 'text';
  const ext = base.slice(dot + 1).toLowerCase();
  if (ext === 'html' || ext === 'htm') return 'html';
  if (ext === 'svg') return 'svg';
  return 'text';
}

export function isPreviewable(path: string): boolean {
  return previewKind(path) !== 'text';
}

// Strict iframe sandbox policy (#296): inline scripts may run inside an
// opaque origin, with no same-origin access, top-level navigation, or forms.
export const IFRAME_SANDBOX = 'allow-scripts';

export function iframeSandboxAttr(): string {
  return IFRAME_SANDBOX;
}

// Trusted read-only static library CDNs permitted inside the sandboxed preview
// iframe (opaque origin via sandbox="allow-scripts", no allow-same-origin, and
// connect-src 'none' so scripts cannot access parent state or exfiltrate data).
export const PREVIEW_CDN_ORIGINS = [
  'https://cdnjs.cloudflare.com',
  'https://cdn.jsdelivr.net',
  'https://unpkg.com',
  'https://esm.sh',
] as const;

const PREVIEW_CDN_LIST = PREVIEW_CDN_ORIGINS.join(' ');

// Strict CSP injected into previewed HTML/SVG documents (#296):
// allows inline scripts/styles, trusted static library CDNs (for Three.js,
// Chart.js, D3, KaTeX, etc.), and data/blob media while blocking arbitrary
// network fetches (connect-src 'none'), frames, objects, forms, and base URI.
export const PREVIEW_CSP = [
  "default-src 'none'",
  `script-src 'unsafe-inline' ${PREVIEW_CDN_LIST}`,
  `style-src 'unsafe-inline' ${PREVIEW_CDN_LIST}`,
  'img-src data: blob:',
  `font-src data: ${PREVIEW_CDN_LIST}`,
  'media-src data:',
  "connect-src 'none'",
  "form-action 'none'",
  "frame-src 'none'",
  "object-src 'none'",
  "base-uri 'none'",
].join('; ');

const LEADING_WS_RE = /^[\uFEFF\s]+/;
const COMMENT_RE = /^<!--[\s\S]*?-->/;
const DOCTYPE_RE = /^<!doctype\b[^>]*>/i;
const HTML_OPEN_RE = /^<html(?:\s+(?:"[^"]*"|'[^']*'|[^>"'])*)?\s*>/i;
const HEAD_OPEN_RE = /^<head(?:\s+(?:"[^"]*"|'[^']*'|[^>"'])*)?\s*>/i;

function skipLeadingTrivia(html: string, start: number): number {
  let pos = start;
  while (pos < html.length) {
    const rest = html.slice(pos);
    const ws = LEADING_WS_RE.exec(rest);
    if (ws) {
      pos += ws[0].length;
      continue;
    }
    const comment = COMMENT_RE.exec(rest);
    if (comment) {
      pos += comment[0].length;
      continue;
    }
    break;
  }
  return pos;
}

export function injectCSP(html: string, csp = PREVIEW_CSP): string {
  const meta = `<meta http-equiv="Content-Security-Policy" content="${csp}">`;
  let pos = skipLeadingTrivia(html, 0);
  let sawDoctype = false;
  const doctype = DOCTYPE_RE.exec(html.slice(pos));
  if (doctype) {
    sawDoctype = true;
    pos = skipLeadingTrivia(html, pos + doctype[0].length);
  }
  let sawHtml = false;
  const htmlOpen = HTML_OPEN_RE.exec(html.slice(pos));
  if (htmlOpen) {
    sawHtml = true;
    pos = skipLeadingTrivia(html, pos + htmlOpen[0].length);
  }
  const headOpen = HEAD_OPEN_RE.exec(html.slice(pos));
  if (headOpen) {
    const at = pos + headOpen[0].length;
    return `${html.slice(0, at)}${meta}${html.slice(at)}`;
  }
  if (sawHtml || sawDoctype) {
    return `${html.slice(0, pos)}<head>${meta}</head>${html.slice(pos)}`;
  }
  return `<!doctype html><html><head><meta charset="utf-8">${meta}</head><body>${html}</body></html>`;
}

export function buildPreviewDocument(path: string, content: string): string {
  const kind = previewKind(path);
  if (kind === 'svg') {
    return [
      '<!doctype html><html><head><meta charset="utf-8">',
      `<meta http-equiv="Content-Security-Policy" content="${PREVIEW_CSP}">`,
      '<style>',
      'html, body { margin: 0; padding: 0; width: 100%; height: 100%; }',
      'body { display: grid; place-items: center; padding: 16px; box-sizing: border-box; background: #fff; overflow: auto; }',
      'svg { max-width: 100%; max-height: 100%; height: auto; display: block; }',
      '</style></head><body>',
      content,
      '</body></html>',
    ].join('');
  }
  return injectCSP(content);
}

export interface PreviewSelection {
  file: TurnFile;
  followLatest: boolean;
}

// latestFileForPath returns the newest TurnFile snapshot for `path` visible
// in `nodeId` along its ancestor chain (respecting fork turn cut-offs).
export function latestFileForPath(nodes: DialogueNode[], nodeId: number, path: string): TurnFile | null {
  const node = nodes.find((n) => n.id === nodeId);
  const lastTurn = node?.turns[node.turns.length - 1];
  if (!lastTurn) return null;
  const chain = seenBy(nodes, lastTurn.id);
  let latest: TurnFile | null = null;
  for (const t of chain) {
    if (!t.files) continue;
    for (const f of t.files) {
      if (f.path === path) latest = f;
    }
  }
  return latest;
}

// selectPreviewFile builds a PreviewSelection when a user clicks a file card:
// if it is the newest snapshot of that path in the current node, followLatest
// is enabled so subsequent turns editing the file smoothly refresh the preview;
// clicking an older historical turn's card pins that historical snapshot.
export function selectPreviewFile(nodes: DialogueNode[], nodeId: number, file: TurnFile): PreviewSelection {
  const latest = latestFileForPath(nodes, nodeId, file.path);
  return { file, followLatest: latest?.id === file.id };
}

// syncPreviewSelection advances an active preview to the latest snapshot when
// followLatest is true and a newer turn has updated the same path.
export function syncPreviewSelection(
  cur: PreviewSelection | null,
  nodes: DialogueNode[],
  nodeId: number,
): PreviewSelection | null {
  if (!cur || !cur.followLatest) return cur;
  const latest = latestFileForPath(nodes, nodeId, cur.file.path);
  if (!latest || latest.id === cur.file.id) return cur;
  return { file: latest, followLatest: true };
}

// handoffLivePreview resolves a live streaming file path to its newly persisted
// TurnFile snapshot once the turn settles, enabling a zero-flicker transition.
export function handoffLivePreview(
  livePath: string,
  nodes: DialogueNode[],
  nodeId: number,
): PreviewSelection | null {
  if (!livePath) return null;
  const latest = latestFileForPath(nodes, nodeId, livePath);
  return latest ? { file: latest, followLatest: true } : null;
}

export interface RectLike {
  left: number;
  top: number;
  width: number;
  height: number;
}

// computeFlipTransform computes an initial CSS transform that places `to`
// over `from` for a FLIP transition, or null when either box is empty or the
// two rects already match within 0.5px.
export function computeFlipTransform(from: RectLike, to: RectLike): string | null {
  if (from.width <= 0 || from.height <= 0 || to.width <= 0 || to.height <= 0) return null;
  const dx = from.left - to.left;
  const dy = from.top - to.top;
  const dw = Math.abs(from.width - to.width);
  const dh = Math.abs(from.height - to.height);
  if (Math.abs(dx) <= 0.5 && Math.abs(dy) <= 0.5 && dw <= 0.5 && dh <= 0.5) return null;
  return `translate(${dx}px, ${dy}px) scale(${from.width / to.width}, ${from.height / to.height})`;
}
