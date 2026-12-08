import { describe, expect, it } from 'vitest';
import type { DialogueNode, Turn, TurnFile } from '@/lib/explorations';
import {
  buildPreviewDocument,
  computeFlipTransform,
  handoffLivePreview,
  iframeSandboxAttr,
  injectCSP,
  isPreviewable,
  latestFileForPath,
  PREVIEW_CDN_ORIGINS,
  PREVIEW_CSP,
  previewKind,
  syncPreviewSelection,
} from '@/lib/file-preview';

describe('previewKind & isPreviewable', () => {
  it('recognizes HTML and SVG files regardless of case or directory depth', () => {
    expect(previewKind('diagram.html')).toBe('html');
    expect(previewKind('pages/index.HTM')).toBe('html');
    expect(previewKind('assets/chart.svg')).toBe('svg');
    expect(previewKind('ICON.SVG')).toBe('svg');
    expect(isPreviewable('diagram.html')).toBe(true);
    expect(isPreviewable('assets/chart.svg')).toBe(true);
  });

  it('treats non-HTML/SVG files, extensionless files, and dotfiles as plain text', () => {
    for (const p of ['notes.md', 'app.js', 'style.css', 'data.json', 'README', '.html', 'dir.html/notes.txt']) {
      expect(previewKind(p), p).toBe('text');
      expect(isPreviewable(p), p).toBe(false);
    }
  });
});

describe('iframeSandboxAttr', () => {
  it('strictly allows only allow-scripts and forbids dangerous sandbox tokens', () => {
    const sandbox = iframeSandboxAttr();
    const tokens = sandbox.trim().split(/\s+/);
    expect(tokens).toEqual(['allow-scripts']);
    for (const forbidden of [
      'allow-same-origin',
      'allow-top-navigation',
      'allow-top-navigation-by-user-activation',
      'allow-forms',
      'allow-popups',
      'allow-modals',
    ]) {
      expect(tokens).not.toContain(forbidden);
    }
  });
});

describe('CSP injection & buildPreviewDocument', () => {
  it('permits only trusted static library CDNs while blocking fetch/XHR, wildcards, and dangerous directives', () => {
    expect(PREVIEW_CSP).toContain("default-src 'none'");
    expect(PREVIEW_CSP).toContain("script-src 'unsafe-inline'");
    expect(PREVIEW_CSP).toContain("style-src 'unsafe-inline'");
    expect(PREVIEW_CSP).toContain("connect-src 'none'");
    expect(PREVIEW_CSP).toContain("form-action 'none'");
    expect(PREVIEW_CSP).toContain("frame-src 'none'");
    expect(PREVIEW_CSP).toContain("object-src 'none'");
    expect(PREVIEW_CSP).toContain("base-uri 'none'");
    expect(PREVIEW_CSP).toMatch(/img-src [^;]*data:/);
    expect(PREVIEW_CSP).not.toContain('*');
    expect(PREVIEW_CSP).not.toContain("'unsafe-eval'");
    expect(PREVIEW_CSP).not.toContain('http://');
    for (const origin of PREVIEW_CDN_ORIGINS) {
      expect(PREVIEW_CSP).toContain(origin);
    }
  });

  it('injects CSP meta as the first element inside <head> (case-insensitive, with attributes)', () => {
    const html = '<!doctype html><html><HEAD data-x="1"><script src="https://evil.example/x.js"></script></HEAD><body>hi</body></html>';
    const out = injectCSP(html);
    const metaIdx = out.indexOf('http-equiv="Content-Security-Policy"');
    const headEnd = out.indexOf('<HEAD data-x="1">') + '<HEAD data-x="1">'.length;
    const scriptIdx = out.indexOf('<script');
    expect(metaIdx).toBeGreaterThan(headEnd);
    expect(metaIdx).toBeLessThan(scriptIdx);
    expect(out).toContain(`content="${PREVIEW_CSP}"`);
  });

  it('inserts <head> with CSP right after <html> when <head> is absent', () => {
    const html = '<html lang="zh"><body><h1>Hi</h1></body></html>';
    const out = injectCSP(html);
    expect(out).toMatch(/<html lang="zh"><head><meta http-equiv="Content-Security-Policy" content="[^"]+"><\/head><body><h1>Hi<\/h1><\/body><\/html>/);
  });

  it('wraps bare HTML fragments in a complete document with CSP', () => {
    const fragment = '<div id="app">Hello</div><script>document.getElementById("app").textContent="OK"</script>';
    const out = injectCSP(fragment);
    expect(out).toContain('<!doctype html>');
    expect(out).toContain('http-equiv="Content-Security-Policy"');
    expect(out).toContain(fragment);
  });

  it('builds a CSP-protected HTML wrapper for SVG files', () => {
    const svg = '<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 100 100"><circle cx="50" cy="50" r="40"/></svg>';
    const out = buildPreviewDocument('diagrams/circle.svg', svg);
    expect(out).toContain('<!doctype html>');
    expect(out).toContain('http-equiv="Content-Security-Policy"');
    expect(out).toContain(svg);
  });

  it('builds a CSP-injected document for HTML files', () => {
    const html = '<!doctype html><html><head><title>T</title></head><body><p>OK</p></body></html>';
    const out = buildPreviewDocument('page.html', html);
    expect(out).toContain('http-equiv="Content-Security-Policy"');
    expect(out).toContain('<title>T</title>');
    expect(out).toContain('<p>OK</p>');
  });

  it('never injects CSP inside an HTML comment containing <head>', () => {
    const html = '<!-- <head> --><!doctype html><html><!-- <head> --><head><script src="https://evil.example/x.js"></script></head><body>hi</body></html>';
    const out = injectCSP(html);
    const metaTag = `<meta http-equiv="Content-Security-Policy" content="${PREVIEW_CSP}">`;
    const metaIdx = out.indexOf(metaTag);
    const realHeadIdx = out.lastIndexOf('<head>');
    const scriptIdx = out.indexOf('<script');
    expect(metaIdx).toBeGreaterThan(realHeadIdx);
    expect(metaIdx).toBeLessThan(scriptIdx);
    // Ensure comments were not modified to contain the CSP meta tag
    expect(out).toContain('<!-- <head> -->');
    expect(out).not.toMatch(/<!--[\s\S]*Content-Security-Policy[\s\S]*-->/);
  });

  it('places CSP before any executable markup appearing before <head>', () => {
    const cases = [
      '<script src="https://evil.example/x.js"></script><head></head><body>hi</body>',
      '<img src="https://evil.example/leak.png"><head></head><body>hi</body>',
      '<!doctype html><link rel="stylesheet" href="https://evil.example/a.css"><html><head></head><body>hi</body></html>',
      '<!-- <head> --><script src="https://evil.example/x.js"></script>',
    ];
    const metaTag = `<meta http-equiv="Content-Security-Policy" content="${PREVIEW_CSP}">`;
    for (const html of cases) {
      const out = injectCSP(html);
      const metaIdx = out.indexOf(metaTag);
      const markupIdx = out.search(/<(?:script|img|link)\b/i);
      expect(metaIdx, html).toBeGreaterThan(-1);
      expect(metaIdx, html).toBeLessThan(markupIdx);
      expect(out, html).not.toMatch(/<!--[\s\S]*Content-Security-Policy[\s\S]*-->/);
    }
  });
});

const file = (id: number, turnId: number, path: string, op: 'create' | 'update' = 'create'): TurnFile => ({
  id, turnId, path, byteSize: 120, lines: 8, op, createdAt: '2026-01-01T00:00:00Z',
});

const turn = (id: number, parentId: number | null, files?: TurnFile[]): Turn => ({
  id,
  parentId,
  question: { text: 'q', attachments: [] },
  reply: 'r',
  meta: { source: 'site', model: 'm', sources: [] },
  createdAt: '2026-01-01T00:00:00Z',
  ...(files ? { files } : {}),
});

describe('latestFileForPath & syncPreviewSelection', () => {
  it('resolves the latest snapshot along the node ancestor chain and respects fork cut-offs', () => {
    const f1 = file(10, 2, 'diagram.html', 'create');
    const f2 = file(15, 3, 'diagram.html', 'update');
    const fChild = file(20, 4, 'notes.md', 'create');
    const main: DialogueNode = {
      id: 1, kind: 'main', name: 'main', parentId: null, forkTurnId: null, createdAt: '2026-01-01T00:00:00Z',
      turns: [turn(1, null), turn(2, 1, [f1]), turn(3, 2, [f2])],
    };
    const child: DialogueNode = {
      id: 2, kind: 'child', name: 'branch', parentId: 1, forkTurnId: 2, createdAt: '2026-01-01T00:00:00Z',
      turns: [turn(4, 2, [fChild])],
    };

    expect(latestFileForPath([main, child], main.id, 'diagram.html')?.id).toBe(15);
    expect(latestFileForPath([main, child], child.id, 'diagram.html')?.id).toBe(10);
    expect(latestFileForPath([main, child], child.id, 'missing.html')).toBeNull();
  });

  it('auto-updates preview when following the latest snapshot and a subsequent turn edits the file', () => {
    const f1 = file(10, 2, 'diagram.html', 'create');
    const f2 = file(15, 3, 'diagram.html', 'update');
    const mainUpdated: DialogueNode = {
      id: 1, kind: 'main', name: 'main', parentId: null, forkTurnId: null, createdAt: '2026-01-01T00:00:00Z',
      turns: [turn(1, null), turn(2, 1, [f1]), turn(3, 2, [f2])],
    };

    const synced = syncPreviewSelection({ file: f1, followLatest: true }, [mainUpdated], mainUpdated.id);
    expect(synced?.file.id).toBe(15);
    expect(synced?.followLatest).toBe(true);
  });

  it('keeps showing a historical snapshot when followLatest is false', () => {
    const f1 = file(10, 2, 'diagram.html', 'create');
    const f2 = file(15, 3, 'diagram.html', 'update');
    const main: DialogueNode = {
      id: 1, kind: 'main', name: 'main', parentId: null, forkTurnId: null, createdAt: '2026-01-01T00:00:00Z',
      turns: [turn(1, null), turn(2, 1, [f1]), turn(3, 2, [f2])],
    };

    const synced = syncPreviewSelection({ file: f1, followLatest: false }, [main], main.id);
    expect(synced?.file.id).toBe(10);
    expect(synced?.followLatest).toBe(false);
  });

  it('hands off a live file path to its newly persisted TurnFile with followLatest enabled', () => {
    const f1 = file(10, 2, 'diagram.html', 'create');
    const main: DialogueNode = {
      id: 1, kind: 'main', name: 'main', parentId: null, forkTurnId: null, createdAt: '2026-01-01T00:00:00Z',
      turns: [turn(1, null), turn(2, 1, [f1])],
    };

    expect(handoffLivePreview('diagram.html', [main], main.id)).toEqual({ file: f1, followLatest: true });
    expect(handoffLivePreview('missing.html', [main], main.id)).toBeNull();
    expect(handoffLivePreview('', [main], main.id)).toBeNull();
  });
});

describe('computeFlipTransform', () => {
  it('computes translate and scale from a side pane rect to fullscreen', () => {
    const from = { left: 600, top: 80, width: 500, height: 600 };
    const to = { left: 0, top: 0, width: 1000, height: 1200 };
    expect(computeFlipTransform(from, to)).toBe('translate(600px, 80px) scale(0.5, 0.5)');
  });

  it('returns null when dimensions are empty or rects match closely', () => {
    expect(computeFlipTransform({ left: 0, top: 0, width: 0, height: 100 }, { left: 0, top: 0, width: 100, height: 100 })).toBeNull();
    expect(computeFlipTransform({ left: 10, top: 20, width: 300, height: 400 }, { left: 10.2, top: 20.1, width: 300.3, height: 400 })).toBeNull();
  });
});
