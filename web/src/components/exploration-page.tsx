import { useEffect, useLayoutEffect, useMemo, useRef, useState, type MouseEvent, type MutableRefObject, type PointerEvent, type ReactNode } from 'react';
import { ArrowUp, ChevronLeft, Copy, ExternalLink, FileText, FolderInput, GitBranch, Pencil, Plus, RotateCcw, Square, Telescope, TextQuote, Trash2, X } from 'lucide-react';
import { toast } from 'sonner';
import { documentParts } from '@/components/analysis-popover';
import { CitedMarkdown } from '@/components/cited-markdown';
import { Confirm } from '@/components/confirm';
import { DialogueToggles, useDialogueToggles } from '@/components/dialogue-toggles';
import { AnswerLinks, Asking, CreditLine, deleteText, Dot, FirstTurnReply, ForkChips, ForkHead, KindMenu, nameOf, OpeningHead, Refusal, Tag, TakeSelection, useFollow, useRuns, withNode, withTurn } from '@/components/exploration-dialogue';
import { QuotedWords, type TurnNo } from '@/components/quote-field';
import { ReportView } from '@/components/exploration-report';
import { FilePreviewPane } from '@/components/file-preview-pane';
import { TurnFiles } from '@/components/turn-files';
import { MathText } from '@/components/math-text';
import { ApiError } from '@/lib/api';
import { setViewingExploration } from '@/lib/background-tasks-store';
import { citationTable } from '@/lib/citations';
import {
  askTurn, carried, forkParentId, forksAt, FULL_TEXT, INTERRUPTED, KINDS, MAX_NODES, nextQuestion, noCarry, openingLayerKey, openingName, openNode, pathTo, retryTurn, stepCarry, turnNoIn, withoutNode,
  type Carry, type CarryEvent, type NewKind, type Opening,
} from '@/lib/dialogue';
import { layerForRun, type DialogueRunSummary } from '@/lib/dialogue-runs';
import { swipeAxis, swipeStarts, type SheetEvent, type SwipeOn } from '@/lib/exploration-sheet';
import { deleteNode, dropExploration, getExploration, isFreeExploration, type DialogueNode, type ExplorationDetail, type ExplorationFile, type Question, type Turn, type TurnFile } from '@/lib/explorations';
import { sourceOfDetail, totalTurns, type OriginLink } from '@/lib/explore-workspace';
import { handoffLivePreview, latestFileForPath, selectPreviewFile, syncPreviewSelection, type PreviewSelection } from '@/lib/file-preview';
import { findLiveFile, type LiveFile } from '@/lib/live-files';
import { readQuestion } from '@/lib/quotes';
import { generateReport, refusalTitle } from '@/lib/reports';
import { Link, navigate } from '@/lib/router';
import { useKeyboardInset } from '@/lib/use-keyboard-inset';
import { cn, highlightsSupported } from '@/lib/utils';

// ExplorationPage is an exploration over the whole of a narrow screen
// (#200): its dialogue, one node at a time. The top bar holds the current
// node's path, each step a way back to it, and ✕. The main node opens on
// the passage and the exploration document; each node reads its turns and
// takes the next question in the box at the foot. A swipe right pulls the
// node tree out from the left (tree), where a tap switches nodes. The top
// bar also writes a new version of the exploration report, read on a page
// pushed in from the right (report), and deletes the exploration. send
// hears what the reader does to the sheet (see exploration-sheet.ts);
// onDetail hears every change to the exploration, onDeleted that it went.
export function ExplorationPage({ id, initialNodeId, tree, report, send, onDetail, onDeleted }: {
  id: number; initialNodeId?: number; tree: boolean; report: boolean; send: (e: SheetEvent) => void; onDetail: (d: ExplorationDetail) => void; onDeleted: (id: number) => void;
}) {
  const onClose = () => send({ type: 'close' });
  const [d, setD] = useState<ExplorationDetail | null>(null);
  useEffect(() => {
    setViewingExploration(id);
    return () => { setViewingExploration(null); };
  }, [id]);
  useEffect(() => {
    let alive = true;
    getExploration(id).then((x) => { if (alive) setD(x); }).catch((ex: unknown) => {
      if (!alive) return;
      toast.error(ex instanceof ApiError ? ex.message : '探索打不开，请稍后再试');
      onClose();
    });
    return () => { alive = false; };
  }, [id]); // eslint-disable-line react-hooks/exhaustive-deps
  const change = (x: ExplorationDetail) => { setD(x); onDetail(x); };

  // a link out to another lesson takes the page's place in the history,
  // so the back from there returns to the lesson, not to this page
  const onLink = (e: MouseEvent) => {
    const a = (e.target as Element).closest('a');
    const href = a?.getAttribute('href');
    if (!a || !href?.startsWith('/') || a.target || e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
    if (new URL(href, location.href).pathname === location.pathname) return;
    e.preventDefault();
    e.stopPropagation();
    navigate(href, { replace: true });
  };

  return (
    <div className="exp-page" onClickCapture={onLink}>
      {d ? <Dialogue d={d} initialNodeId={initialNodeId} tree={tree} send={send} onDetail={change} onDeleted={() => onDeleted(d.id)} /> : (
        <>
          <header className="exp-page-head">
            <Telescope className="exp-page-mark" aria-hidden />
            <span className="exp-page-crumbs" />
            <button type="button" className="exp-page-icon exp-page-close" aria-label="关闭" onClick={onClose}><X /></button>
          </header>
          <p className="analysis-wait exp-page-loading">正在加载…</p>
        </>
      )}
      {d && report ? (
        <div className="exp-page-report">
          <ReportView exp={d.id} onBack={onClose} />
        </div>
      ) : null}
    </div>
  );
}

// EmbeddedExplorationPage embeds the mobile dialogue inside the standalone
// /explore workspace on narrow screens (#309), reusing the swipeable node tree,
// report overlay, and file preview overlay while keeping the workspace shell.
export function EmbeddedExplorationPage({
  detail: d, initialNodeId, initialRun, originLink, onDetail, onRename, onMove, onDeleted,
}: {
  detail: ExplorationDetail; initialNodeId?: number; initialRun?: DialogueRunSummary | null;
  originLink?: OriginLink | null; onDetail: (d: ExplorationDetail) => void;
  onRename?: () => void; onMove?: () => void; onDeleted: (id: number) => void;
}) {
  const [tree, setTree] = useState(false);
  const [report, setReport] = useState(false);
  useEffect(() => {
    setViewingExploration(d.id);
    return () => { setViewingExploration(null); };
  }, [d.id]);
  useEffect(() => {
    setTree(false);
    setReport(false);
  }, [d.id]);
  const send = (e: SheetEvent) => {
    switch (e.type) {
      case 'swipe':
        setTree((open) => (open ? e.dx > -60 : e.dx > 60));
        break;
      case 'tapBeside':
      case 'pickNode':
        setTree(false);
        break;
      case 'openReport':
        setReport(true);
        break;
      case 'close':
        if (report) setReport(false);
        else if (tree) setTree(false);
        break;
      default:
        break;
    }
  };
  return (
    <div className="exp-page exp-page-embedded">
      <Dialogue
        d={d}
        initialNodeId={initialNodeId}
        initialRun={initialRun}
        embedded
        originLink={originLink}
        tree={tree}
        send={send}
        onDetail={onDetail}
        onRename={onRename}
        onMove={onMove}
        onDeleted={() => onDeleted(d.id)}
      />
      {report ? (
        <div className="exp-page-report">
          <ReportView exp={d.id} onBack={() => setReport(false)} />
        </div>
      ) : null}
    </div>
  );
}

// the node tree drawer's width: most of the screen, some of the page
// left showing beside it
const drawerWidth = () => Math.min(296, innerWidth - 56);

// swipeOn is what a press on target starts on, for the swipe that pulls
// out the node tree (see swipeStarts)
function swipeOn(target: EventTarget | null): SwipeOn {
  const t = target instanceof Element ? target : null;
  if (t?.closest('.exp-tree-row.deletable')) return 'row';
  if (t?.closest('pre, table, .exp-page-crumbs')) return 'sideways';
  if (t?.closest('.dlg-reply')) return 'reply';
  return 'page';
}

// useDrawerSwipe is the swipe that pulls the node tree out and puts it
// away (see exploration-sheet.ts): handlers for the page, how much of the
// drawer shows (following the finger), and whether a swipe is under way.
function useDrawerSwipe(tree: boolean, send: (e: SheetEvent) => void, W: number) {
  const [drag, setDrag] = useState<number | null>(null);
  const press = useRef<{ id: number; x: number; y: number; axis: 'x' | 'y' | null } | null>(null);
  const swiped = useRef(false);
  const handlers = {
    onPointerDown: (e: PointerEvent<HTMLDivElement>) => {
      swiped.current = false;
      const left = e.clientX - e.currentTarget.getBoundingClientRect().left;
      press.current = (e.pointerType !== 'mouse' || e.button === 0) && swipeStarts({ x: left, on: swipeOn(e.target), tree })
        ? { id: e.pointerId, x: e.clientX, y: e.clientY, axis: null } : null;
    },
    onPointerMove: (e: PointerEvent<HTMLDivElement>) => {
      const p = press.current;
      if (!p || p.id !== e.pointerId) return;
      const dx = e.clientX - p.x;
      if (!p.axis) {
        p.axis = swipeAxis(dx, e.clientY - p.y);
        if (p.axis !== 'x') { if (p.axis) press.current = null; return; }
        e.currentTarget.setPointerCapture(e.pointerId);
        getSelection()?.removeAllRanges();
      }
      setDrag(Math.max(0, Math.min(W, (tree ? W : 0) + dx)));
    },
    onPointerUp: (e: PointerEvent<HTMLDivElement>) => {
      const p = press.current;
      press.current = null;
      if (!p || p.id !== e.pointerId || p.axis !== 'x') return;
      swiped.current = true;
      setDrag(null);
      if (e.type === 'pointerup') send({ type: 'swipe', dx: e.clientX - p.x });
    },
    // the click that ends a swipe is not a tap on what it ended over
    onClickCapture: (e: MouseEvent) => { if (swiped.current) { swiped.current = false; e.preventDefault(); e.stopPropagation(); } },
  };
  return { handlers: { ...handlers, onPointerCancel: handlers.onPointerUp }, shown: drag ?? (tree ? W : 0), swiping: drag != null };
}

// a selection painted grey in its reply while the box carries it
const CARRIED = 'exp-carried';
const EMPTY_LIVE_FILES: LiveFile[] = [];

// a report being written from the top bar: under way, written (the
// version kept), or stopped (why)
type ReportRun = { status: 'idle' } | { status: 'running' } | { status: 'done'; version: number } | { status: 'refused'; code: string; message: string };

function Dialogue({ d, initialNodeId, initialRun, embedded = false, originLink, tree, send, onDetail, onRename, onMove, onDeleted }: {
  d: ExplorationDetail; initialNodeId?: number; initialRun?: DialogueRunSummary | null;
  embedded?: boolean; originLink?: OriginLink | null;
  tree: boolean; send: (e: SheetEvent) => void; onDetail: (d: ExplorationDetail) => void;
  onRename?: () => void; onMove?: () => void; onDeleted: () => void;
}) {
  const onClose = () => send({ type: 'close' });
  const main = d.nodes.find((n) => n.kind === 'main')!;
  const free = isFreeExploration(d);
  const [current, setCurrent] = useState(() => (initialNodeId && d.nodes.some((n) => n.id === initialNodeId) ? initialNodeId : main.id));
  const detailRef = useRef(d);
  detailRef.current = d;
  const applyDetail = (fn: (cur: ExplorationDetail) => ExplorationDetail) => {
    const next = fn(detailRef.current);
    detailRef.current = next;
    onDetail(next);
  };
  // nodes being opened show in place while their first reply runs, and become
  // the node once kept; reader can still switch nodes independently
  const [viewingOpeningKey, setViewingOpeningKey] = useState<string | null>(null);
  const viewingOpeningKeyRef = useRef<string | null>(null);
  viewingOpeningKeyRef.current = viewingOpeningKey;
  const openingSeq = useRef(0);
  const justOpened = useRef<number | null>(null);
  const initialNodeIdRef = useRef(initialNodeId);
  initialNodeIdRef.current = initialNodeId;
  const didInitialFocus = useRef(false);
  // full-screen file preview overlay on narrow screens (#296) and live file overlay
  const fileCache = useRef<Map<number, ExplorationFile>>(new Map());
  const [preview, setPreview] = useState<PreviewSelection | null>(null);
  const [livePreview, setLivePreview] = useState<{ layer: string; key: string; path: string } | null>(null);
  const livePreviewRef = useRef(livePreview);
  livePreviewRef.current = livePreview;
  const lastLiveFilesRef = useRef<Map<string, LiveFile[]>>(new Map());
  useEffect(() => {
    didInitialFocus.current = false;
    setCurrent(initialNodeId && d.nodes.some((n) => n.id === initialNodeId) ? initialNodeId : main.id);
    setViewingOpeningKey(null);
    setPreview(null);
    setLivePreview(null);
    lastLiveFilesRef.current.clear();
  }, [d.id]); // eslint-disable-line react-hooks/exhaustive-deps
  useEffect(() => {
    if (initialNodeId && d.nodes.some((n) => n.id === initialNodeId)) {
      setViewingOpeningKey(null);
      setCurrent(initialNodeId);
    }
  }, [initialNodeId, d.id]); // eslint-disable-line react-hooks/exhaustive-deps
  const settleLiveFiles = (layer: string, savedFiles: TurnFile[] | undefined, nextDetail: ExplorationDetail, targetNodeId: number) => {
    const prevFiles = lastLiveFilesRef.current.get(layer) ?? [];
    if (savedFiles?.length && prevFiles.length) {
      for (const sf of savedFiles) {
        const lf = findLiveFile(prevFiles, sf.path);
        if (lf?.hasSnapshot) {
          fileCache.current.set(sf.id, { ...sf, content: lf.content });
        }
      }
    }
    const lp = livePreviewRef.current;
    if (lp && lp.layer === layer) {
      const targetPath = lp.path || findLiveFile(prevFiles, lp.key)?.path || '';
      const handed = handoffLivePreview(targetPath, nextDetail.nodes, targetNodeId);
      if (handed) setPreview(handed);
      setLivePreview(null);
    }
    lastLiveFilesRef.current.delete(layer);
  };

  const { pendingFor, refusedFor, stoppingFor, anyPending, openings, runningNodeIds, setRefused, clearRefused, go, stop } = useRuns(d.id, {
    onAttach: (summary) => {
      if (initialNodeIdRef.current || didInitialFocus.current) return;
      didInitialFocus.current = true;
      const target = layerForRun(summary);
      if (target.opening) {
        setViewingOpeningKey(target.layer);
        const pid = forkParentId(detailRef.current.nodes, target.opening.fork);
        if (pid != null) setCurrent(pid);
      } else if (summary.nodeId && detailRef.current.nodes.some((n) => n.id === summary.nodeId)) {
        setCurrent(summary.nodeId);
      }
    },
    onSettled: (summary, result, layer) => {
      if (summary.kind === 'node') {
        const stillViewing = viewingOpeningKeyRef.current === layer;
        if (stillViewing) setViewingOpeningKey(null);
        if (result) {
          const n = result as DialogueNode;
          const nextDetail = withNode(detailRef.current, n);
          applyDetail(() => nextDetail);
          settleLiveFiles(layer, n.turns[0]?.files, nextDetail, n.id);
          if (stillViewing) {
            justOpened.current = n.id;
            setCurrent(n.id);
          }
        } else {
          settleLiveFiles(layer, undefined, detailRef.current, current);
        }
        return;
      }
      if (result && summary.nodeId) {
        const turn = result as Turn;
        const nextDetail = withTurn(detailRef.current, summary.nodeId, turn);
        applyDetail(() => nextDetail);
        settleLiveFiles(layer, turn.files, nextDetail, summary.nodeId);
      } else {
        settleLiveFiles(layer, undefined, detailRef.current, summary.nodeId ?? current);
      }
    },
    onReload: (fresh, layer) => {
      if (viewingOpeningKeyRef.current === layer) setViewingOpeningKey(null);
      applyDetail(() => fresh);
      const targetNodeId = Number(layer);
      settleLiveFiles(layer, undefined, fresh, Number.isFinite(targetNodeId) && targetNodeId > 0 ? targetNodeId : main.id);
    },
    onNoActiveRuns: () => {
      if (totalTurns(detailRef.current) > 0) return;
      void getExploration(d.id).then((fresh) => {
        if (detailRef.current.id === fresh.id && totalTurns(fresh) > 0) {
          applyDetail(() => fresh);
        }
      }).catch(() => {});
    },
  }, initialRun);
  const activeOpening = viewingOpeningKey ? openings.find((o) => o.key === viewingOpeningKey) ?? null : null;
  // the node shown may be gone (deleted with its parent)
  const node = d.nodes.find((n) => n.id === current) ?? main;
  const path = pathTo(d.nodes, node.id);
  useEffect(() => {
    setPreview((cur) => syncPreviewSelection(cur, d.nodes, node.id));
  }, [d.nodes, node.id]);
  const openFile = (f: TurnFile) => { setLivePreview(null); setPreview(selectPreviewFile(d.nodes, node.id, f)); };
  const latestPreview = preview ? latestFileForPath(d.nodes, node.id, preview.file.path) : null;
  const previewIsHistorical = !!(preview && latestPreview && latestPreview.id !== preview.file.id);
  // what the next question carries, the words in the box, and whether the
  // kinds of node are offered over it
  const [carry, setCarry] = useState<Carry>(noCarry);
  const [text, setText] = useState('');
  const [menu, setMenu] = useState(false);
  const [carriedRange, setCarriedRange] = useState<Range | null>(null);
  const carryDo = (e: CarryEvent) => {
    setCarry((c) => stepCarry(c, e));
    if (e.type === 'unselect' || e.type === 'sent') setCarriedRange(null);
  };
  const open = (to: number) => { setViewingOpeningKey(null); clearRefused(); setCurrent(to); carryDo({ type: 'sent' }); setMenu(false); };
  const openOpening = (openingKey: string) => {
    const found = openings.find((o) => o.key === openingKey);
    if (!found) return;
    const pid = forkParentId(d.nodes, found.opening.fork);
    if (pid != null) setCurrent(pid);
    clearRefused();
    setViewingOpeningKey(found.key);
    carryDo({ type: 'sent' });
    setMenu(false);
  };

  const W = drawerWidth();
  const { handlers, shown, swiping } = useDrawerSwipe(tree, send, W);

  // 生成探索报告 writes a new version; 查看 pushes its page in
  const [reportRun, setReportRun] = useState<ReportRun>({ status: 'idle' });
  const reportAbort = useRef<AbortController | null>(null);
  useEffect(() => () => reportAbort.current?.abort(), []);
  const writeReport = async () => {
    reportAbort.current?.abort();
    const ac = new AbortController();
    reportAbort.current = ac;
    setReportRun({ status: 'running' });
    const end = await generateReport(d.id, () => {}, ac.signal);
    if (ac.signal.aborted) return;
    setReportRun(end.ok ? { status: 'done', version: end.report.version } : { status: 'refused', code: end.code, message: end.message });
  };

  // 删除探索, asked first
  const [dropping, setDropping] = useState(false);
  const removeExploration = async () => {
    try {
      await dropExploration(d.id);
    } catch (ex) {
      toast.error(ex instanceof ApiError ? ex.message : '删除失败，请稍后再试');
      return;
    }
    setDropping(false);
    send({ type: 'deleted' });
    onDeleted();
  };

  // a node being deleted, asked first; the node and those under it go,
  // and the reader on its path goes back to its parent
  const [deleting, setDeleting] = useState<DialogueNode | null>(null);
  const removeNode = async () => {
    if (!deleting) return;
    try {
      await deleteNode(d.id, deleting.id);
    } catch (e) {
      toast.error(e instanceof ApiError ? e.message : '删除失败，请稍后再试');
      return;
    }
    const nodes = withoutNode(detailRef.current.nodes, deleting.id);
    if (deleting.parentId != null && path.some((n) => !nodes.includes(n))) open(deleting.parentId);
    applyDetail((cur) => ({ ...cur, nodes }));
    setDeleting(null);
  };

  // the selection carried shows grey in its reply
  useEffect(() => {
    if (!highlightsSupported() || !carriedRange) return undefined;
    CSS.highlights.set(CARRIED, new Highlight(carriedRange));
    return () => { CSS.highlights.delete(CARRIED); };
  }, [carriedRange]);

  const { togglePrefs, updateTogglePrefs, followupCap, effectiveToggles } = useDialogueToggles();

  const retry = async (atNodeId: number, t: Turn) => {
    const layer = String(atNodeId);
    const got = await go(layer, t.question, (on, s) => retryTurn(d.id, t.id, on, s, effectiveToggles), { retry: t.id });
    if (got) {
      const turn = got as Turn;
      const nextDetail = withTurn(detailRef.current, atNodeId, turn);
      applyDetail(() => nextDetail);
      settleLiveFiles(layer, turn.files, nextDetail, atNodeId);
    } else {
      settleLiveFiles(layer, undefined, detailRef.current, atNodeId);
    }
  };

  const isOpening = !!activeOpening;
  const activeLayer = activeOpening ? activeOpening.key : String(node.id);
  const mine = pendingFor(activeLayer);
  const mineFiles = mine?.run.files ?? EMPTY_LIVE_FILES;
  if (mine && mine.run.files.length > 0) {
    lastLiveFilesRef.current.set(activeLayer, mine.run.files);
  }
  useEffect(() => {
    if (!livePreview) return;
    if (livePreview.layer !== activeLayer || !mine) {
      setLivePreview(null);
      return;
    }
    const matched = findLiveFile(mineFiles, livePreview.key) ?? findLiveFile(mineFiles, livePreview.path);
    if (matched && (matched.key !== livePreview.key || matched.path !== livePreview.path)) {
      setLivePreview((cur) => (cur && cur.layer === activeLayer ? { ...cur, key: matched.key, path: matched.path } : cur));
    }
  }, [livePreview, activeLayer, mine, mineFiles]);
  const openLiveFile = (f: LiveFile) => {
    setPreview(null);
    setLivePreview({ layer: activeLayer, key: f.key, path: f.path });
  };
  const activeLiveForPane = livePreview && livePreview.layer === activeLayer
    ? (findLiveFile(mineFiles, livePreview.key) ?? findLiveFile(mineFiles, livePreview.path))
    : (preview && preview.followLatest ? findLiveFile(mineFiles, preview.file.path) : null);
  const paneSavedFile = preview?.file
    ?? (activeLiveForPane?.path ? latestFileForPath(d.nodes, node.id, activeLiveForPane.path) : null);
  const activeLiveFileKey = activeLiveForPane?.key ?? null;
  const mineStopping = stoppingFor(activeLayer);
  const stopped = isOpening ? null : refusedFor(String(node.id));
  const full = d.nodes.length >= MAX_NODES;
  const next = nextQuestion(node, d.nodes, carry, text);
  const tooLong = next.to === 'turn' && stopped?.code === 'context_too_long' ? '这个节点已经太长，从更早的一轮开节点继续' : '';
  const blocked = next.to === 'none' ? next.reason : tooLong;
  // the box sends: on in this node, or a new node, opened only now its
  // first question goes, and gone to once it is kept
  const submit = async () => {
    if (mine || next.to === 'none' || tooLong) return;
    const at = node.id;
    setText('');
    carryDo({ type: 'sent' });
    setMenu(false);
    if (next.to === 'turn') {
      const layer = String(at);
      const t = await go(layer, next.question, (on, s) => askTurn(d.id, next.after, next.question, on, s, effectiveToggles));
      if (t) {
        const turn = t as Turn;
        const nextDetail = withTurn(detailRef.current, at, turn);
        applyDetail(() => nextDetail);
        settleLiveFiles(layer, turn.files, nextDetail, at);
      } else {
        settleLiveFiles(layer, undefined, detailRef.current, at);
      }
      return;
    }
    const layer = openingLayerKey(`local-${++openingSeq.current}`);
    const nextOpening: Opening = { kind: next.kind, fork: next.fork };
    setViewingOpeningKey(layer);
    const n = await go(layer, next.question, (on, s) => openNode(d.id, next.fork, next.kind, next.question, on, s, effectiveToggles), { opening: nextOpening });
    const stillViewing = viewingOpeningKeyRef.current === layer;
    if (!n) {
      if (stillViewing) setViewingOpeningKey(null);
      settleLiveFiles(layer, undefined, detailRef.current, at);
      const r = refusedFor(layer);
      if (r) {
        clearRefused(layer);
        // nothing kept: back in the node it was asked from, saying why
        setRefused(String(at), { ...r, layer: String(at) });
      }
      return;
    }
    const savedNode = n as DialogueNode;
    const nextDetail = withNode(detailRef.current, savedNode);
    applyDetail(() => nextDetail);
    settleLiveFiles(layer, savedNode.turns[0]?.files, nextDetail, savedNode.id);
    if (stillViewing) {
      setViewingOpeningKey(null);
      justOpened.current = savedNode.id;
      setCurrent(savedNode.id);
    }
  };

  const scroller = useRef<HTMLDivElement>(null);
  // the path shows its end, the current node, however long it runs
  const crumbs = useRef<HTMLElement>(null);
  useLayoutEffect(() => { if (crumbs.current) crumbs.current.scrollLeft = crumbs.current.scrollWidth; }, [node.id, isOpening]);
  // a node opens at its top; a reply streaming in keeps the end in view
  // while the reader stays there (useFollow)
  // (a node just opened from a reply the reader followed to its end opens
  // at its end)
  const { onScroll, follow } = useFollow(scroller, mine, node.turns.length);
  useLayoutEffect(() => {
    const el = scroller.current;
    if (el) el.scrollTop = justOpened.current === node.id && follow.current ? el.scrollHeight : 0;
    justOpened.current = null;
  }, [node.id]); // eslint-disable-line react-hooks/exhaustive-deps

  // the turn a new node would fork from, marked in the dialogue
  const forkAt = carry.fork ?? (carry.kind ? carry.selection?.turn ?? null : null);
  const turnNo = (id: number) => node.turns.findIndex((t) => t.id === id) + 1;
  // a quote's tag names its turn in its node
  const quoteTurn: TurnNo = turnNoIn(d.nodes);
  const hint = carried(node, sourceOfDetail(d));
  const hasTurns = totalTurns(d) > 0;
  return (
    <div className={cn('exp-page-dlg', swiping && 'swiping')} {...handlers}>
      <header className="exp-page-head">
        {isOpening
          ? <button type="button" className="exp-page-icon" aria-label="回到上一层" onClick={() => setViewingOpeningKey(null)}><ChevronLeft /></button>
          : path.length > 1
            ? <button type="button" className="exp-page-icon" aria-label="回到上一层" onClick={() => open(path[path.length - 2].id)}><ChevronLeft /></button>
            : <Telescope className="exp-page-mark" aria-hidden />}
        <nav className="exp-page-crumbs" aria-label="节点路径" ref={crumbs}>
          {path.map((n, i) => (
            <button type="button" key={n.id} className={cn('exp-page-crumb', `kind-${n.kind}`, i === path.length - 1 && !isOpening && 'current')}
              aria-current={i === path.length - 1 && !isOpening ? 'location' : undefined} onClick={() => open(n.id)}>
              {i ? <span className="exp-page-sep" aria-hidden>›</span> : null}
              <Dot kind={n.kind} /><span>{n.kind === 'main' ? d.title : n.name}</span>
            </button>
          ))}
          {activeOpening ? (
            <span className={cn('exp-page-crumb current', `kind-${activeOpening.opening.kind}`)} aria-current="location">
              <span className="exp-page-sep" aria-hidden>›</span><Dot kind={activeOpening.opening.kind} /><span>{openingName(activeOpening.opening.kind)}</span>
            </span>
          ) : null}
        </nav>
        {embedded && originLink ? (
          <Link href={originLink.href} className="exp-page-icon" aria-label={originLink.label} title={originLink.label}><ExternalLink /></Link>
        ) : null}
        {embedded && free && onRename ? (
          <button type="button" className="exp-page-icon" aria-label="重命名探索" title="重命名" onClick={onRename}><Pencil /></button>
        ) : null}
        {embedded && free && onMove ? (
          <button type="button" className="exp-page-icon" aria-label="移动到项目" title="移动到项目" onClick={onMove}><FolderInput /></button>
        ) : null}
        <button type="button" className={cn('exp-page-icon', reportRun.status === 'running' && 'busy')} aria-label="生成探索报告"
          title={anyPending ? '所有节点回答完以后才能生成' : !hasTurns ? '第一轮回答完成后才能生成' : '生成探索报告'} disabled={anyPending || !hasTurns || reportRun.status === 'running'} onClick={() => void writeReport()}><FileText /></button>
        <button type="button" className="exp-page-icon" aria-label="删除探索" onClick={() => setDropping(true)}><Trash2 /></button>
        {!embedded ? (
          /* the most used button kept clear of the dangerous one */
          <button type="button" className="exp-page-icon exp-page-close" aria-label="关闭" onClick={onClose}><X /></button>
        ) : null}
      </header>
      {reportRun.status === 'running' ? <div className="exp-page-banner" role="status"><span className="exp-page-pulse">探索报告生成中…</span></div> : null}
      {reportRun.status === 'done' ? (
        <div className="exp-page-banner" role="status">
          <span>已生成 · 第 {reportRun.version} 版</span>
          <button type="button" onClick={() => send({ type: 'openReport' })}>查看</button>
          <button type="button" className="exp-page-banner-x" aria-label="收起" onClick={() => setReportRun({ status: 'idle' })}><X /></button>
        </div>
      ) : null}
      {reportRun.status === 'refused' ? (
        <div className="exp-page-banner refused" role="alert">
          <span><b>{refusalTitle(reportRun.code)}</b>{reportRun.message}</span>
          <button type="button" className="exp-page-banner-x" aria-label="收起" onClick={() => setReportRun({ status: 'idle' })}><X /></button>
        </div>
      ) : null}
      <div className="exp-page-scroll" ref={scroller} onScroll={onScroll}>
        {activeOpening ? (
          <>
            <div className="dlg-forkhead"><OpeningHead d={d} opening={activeOpening.opening} /></div>
            {mine ? <Asking paper={!!d.paperId} question={mine.question} run={mine.run} kind={activeOpening.opening.kind} asked={<AskedBubble question={mine.question} turnNo={quoteTurn} />} activeLiveFileKey={activeLiveFileKey} onOpenLiveFile={openLiveFile} /> : null}
          </>
        ) : (
          <>
            {node.kind === 'main' ? (!free && d.quote ? <blockquote className="exp-page-quote"><MathText text={d.quote} /></blockquote> : null) : <ForkHead d={d} node={node} />}
            {hint ? <p className="dlg-carried">{hint}</p> : null}
            {node.turns.map((t, i) => (
              mine?.retry === t.id ? <Asking paper={!!d.paperId} key={t.id} question={mine.question} run={mine.run} kind={node.kind} asked={<AskedBubble question={mine.question} turnNo={quoteTurn} />} activeLiveFileKey={activeLiveFileKey} onOpenLiveFile={openLiveFile} /> : (
                <TurnView key={t.id} d={d} turn={t} first={node.kind === 'main' && i === 0 && !free} last={i === node.turns.length - 1}
                  busy={!!mine} full={full} forking={forkAt === t.id} selected={carry.selection?.turn === t.id} turnNo={quoteTurn}
                  activeFileId={preview?.file.id ?? null} fileCache={fileCache} openings={openings} runningNodeIds={runningNodeIds} onOpenOpening={openOpening}
                  onRetry={(turn) => void retry(node.id, turn)} onOpen={open} onOpenFile={openFile} onFork={() => { carryDo({ type: 'fork', turn: t.id }); setMenu(true); }} />
              )
            ))}
            {mine && mine.retry == null ? <Asking paper={!!d.paperId} question={mine.question} run={mine.run} kind={node.kind} asked={<AskedBubble question={mine.question} turnNo={quoteTurn} />} activeLiveFileKey={activeLiveFileKey} onOpenLiveFile={openLiveFile} /> : null}
            {stopped?.message ? <Refusal refused={stopped} /> : null}
          </>
        )}
        <TakeSelection scroller={scroller} label="带上" icon={<Plus />} onTake={(t) => { carryDo({ type: 'select', selection: { turn: t.turn, text: t.text } }); setCarriedRange(t.range); }} />
      </div>
      <Composer text={text} onText={setText} busy={!!mine} stopping={mineStopping} blocked={blocked} ready={next.to !== 'none' && !tooLong}
        placeholder={carry.kind ? `问点什么，开一个新的${KINDS[carry.kind].label}…` : carry.selection ? '就这段接着问…' : '接着问…'}
        menu={menu} onMenu={setMenu} full={full} menuDisabled={isOpening || !node.turns.length}
        menuHead={`开一个新节点 · ${forkAt != null && forkAt !== node.turns[node.turns.length - 1]?.id ? `从第 ${turnNo(forkAt)} 轮岔出` : '从最后一轮岔出'}`}
        tags={(
          <>
            {carry.kind ? <Tag className={`kind-${carry.kind}`} label={`去掉${KINDS[carry.kind].label}`} onX={() => carryDo({ type: 'unkind' })}><Dot kind={carry.kind} />{KINDS[carry.kind].label}</Tag> : null}
            {carry.fork != null ? <Tag className="fork" label="去掉岔出点" onX={() => carryDo({ type: 'unfork' })}><GitBranch />第 {turnNo(carry.fork)} 轮</Tag> : null}
            {carry.selection ? (
              <Tag className="selection" label="去掉选段" onX={() => carryDo({ type: 'unselect' })}>
                <TextQuote />{carry.selection.text.length > 10 ? `${carry.selection.text.slice(0, 10)}…` : carry.selection.text}
              </Tag>
            ) : null}
          </>
        )}
        onKind={(k) => { carryDo({ type: 'kind', kind: k }); setMenu(false); }} kind={carry.kind} onSend={() => void submit()} onStop={() => void stop(activeLayer)}
        embedded={embedded}
        searchEnabled={effectiveToggles.webSearch}
        toggles={<DialogueToggles prefs={togglePrefs} capability={followupCap} disabled={!!mine} onChange={updateTogglePrefs} />} />
      {/* the left edge hints at the drawer */}
      <span className="exp-page-edge" aria-hidden style={{ opacity: shown ? 0 : 1 }} />
      <div className={cn('exp-tree-scrim', !swiping && 'settled')} style={{ opacity: (shown / W) * 0.32, pointerEvents: tree ? 'auto' : 'none' }}
        onClick={() => send({ type: 'tapBeside' })} aria-hidden />
      <aside className={cn('exp-tree', !swiping && 'settled', shown > 0 && 'out')} style={{ width: W, transform: `translateX(${shown - W}px)` }}
        aria-label="节点树" aria-hidden={!tree} inert={!tree}>
        <div className="exp-tree-head"><b>节点树</b><span>{d.nodes.length} 个节点</span></div>
        <Tree nodes={d.nodes} parent={null} current={node.id} path={path.map((n) => n.id)} runningNodeIds={runningNodeIds}
          onPick={(n) => { open(n.id); send({ type: 'pickNode' }); }} onDelete={setDeleting} />
        <p className="exp-tree-hint">左滑节点可以删除</p>
      </aside>
      <Confirm open={dropping} title="删除这个探索？" confirm="删除" onConfirm={removeExploration} onClose={() => setDropping(false)}>
        探索文档、整个探索对话和探索报告都会删除，无法恢复。
      </Confirm>
      <Confirm open={!!deleting} title={deleting ? `删除节点「${deleting.name}」？` : ''} confirm="删除" onConfirm={removeNode} onClose={() => setDeleting(null)}>
        {deleting ? deleteText(d.nodes, deleting) : null}
      </Confirm>
      <FilePreviewPane
        expId={d.id}
        file={paneSavedFile}
        liveFile={activeLiveForPane}
        isHistorical={previewIsHistorical}
        onJumpLatest={latestPreview ? () => setPreview({ file: latestPreview, followLatest: true }) : undefined}
        mode="overlay"
        onClose={() => { setPreview(null); setLivePreview(null); }}
        cache={fileCache}
      />
    </div>
  );
}

// Tree is the nodes under parent (the main node, under none), each with
// how many turns it has and the nodes under it: the current node marked,
// the nodes on the path to it darker. A row swiped left shows 删除 (none
// on the main node's), one row at a time.
function Tree({ nodes, parent, current, path, runningNodeIds, onPick, onDelete, swiped: shared }: {
  nodes: DialogueNode[]; parent: number | null; current: number; path: number[]; runningNodeIds: Set<number>; onPick: (n: DialogueNode) => void; onDelete: (n: DialogueNode) => void;
  swiped?: [number | null, (id: number | null) => void];
}) {
  const own = useState<number | null>(null);
  const [swiped, setSwiped] = shared ?? own;
  const kids = nodes.filter((n) => n.parentId === parent);
  if (!kids.length) return null;
  return (
    <ul className={cn('exp-tree-list', parent == null && 'root')}>
      {kids.map((n) => (
        <li key={n.id}>
          <TreeRow n={n} current={n.id === current} onPath={path.includes(n.id)} running={runningNodeIds.has(n.id)} open={swiped === n.id}
            onOpen={(on) => setSwiped(on ? n.id : null)} onPick={() => onPick(n)} onDelete={() => { setSwiped(null); onDelete(n); }} />
          <Tree nodes={nodes} parent={n.id} current={current} path={path} runningNodeIds={runningNodeIds} onPick={onPick} onDelete={onDelete} swiped={[swiped, setSwiped]} />
        </li>
      ))}
    </ul>
  );
}

// how far a row slides left to show 删除
const ROW_REVEAL = 72;

// TreeRow is a node in the tree. Swiped left (any node but the main one)
// it slides over to show 删除, settling open past half way; a tap on a row
// slid open closes it rather than picking it.
function TreeRow({ n, current, onPath, running, open, onOpen, onPick, onDelete }: {
  n: DialogueNode; current: boolean; onPath: boolean; running: boolean; open: boolean; onOpen: (on: boolean) => void; onPick: () => void; onDelete: () => void;
}) {
  const can = n.kind !== 'main';
  const [drag, setDrag] = useState<number | null>(null);
  const press = useRef<{ id: number; x: number; y: number; axis: 'x' | 'y' | null } | null>(null);
  const moved = useRef(false);
  const at = drag ?? (open ? -ROW_REVEAL : 0);
  return (
    <div className={cn('exp-tree-slot', drag != null && 'dragging', open && 'open')}
      onPointerDown={(e) => { moved.current = false; press.current = can ? { id: e.pointerId, x: e.clientX, y: e.clientY, axis: null } : null; }}
      onPointerMove={(e) => {
        const p = press.current;
        if (!p || p.id !== e.pointerId) return;
        const dx = e.clientX - p.x;
        if (!p.axis) {
          p.axis = swipeAxis(dx, e.clientY - p.y);
          if (p.axis !== 'x') { if (p.axis) press.current = null; return; }
          e.currentTarget.setPointerCapture(e.pointerId);
        }
        setDrag(Math.max(-ROW_REVEAL, Math.min(0, (open ? -ROW_REVEAL : 0) + dx)));
      }}
      onPointerUp={(e) => {
        const p = press.current;
        press.current = null;
        if (!p || p.id !== e.pointerId || p.axis !== 'x') return;
        moved.current = true;
        onOpen((drag ?? 0) < -ROW_REVEAL / 2);
        setDrag(null);
      }}
      onPointerCancel={() => { press.current = null; setDrag(null); }}>
      {can ? <button type="button" className="exp-tree-delete" style={{ width: ROW_REVEAL }} tabIndex={open ? 0 : -1} onClick={onDelete}><Trash2 />删除</button> : null}
      <button type="button" className={cn('exp-tree-row', can && 'deletable', current && 'current', onPath && 'on-path')} style={{ transform: at ? `translateX(${at}px)` : undefined }}
        aria-current={current ? 'location' : undefined}
        onClick={() => { if (moved.current) { moved.current = false; return; } if (open) { onOpen(false); return; } onPick(); }}>
        <Dot kind={n.kind} /><span className="exp-tree-name">{nameOf(n)}</span><small>{running ? '生成中…' : `${n.turns.length} 轮`}</small>
      </button>
    </div>
  );
}

// AskedBubble is a question as asked, the selection it carried (if any)
// above it in grey; passages quoted in its words (on a wide screen) are
// tags among them.
function AskedBubble({ question: q, turnNo }: { question: Question; turnNo: TurnNo }) {
  const { above } = readQuestion(q);
  return (
    <div className="exp-page-asked">
      {above.map((a, i) => <div key={i} className="exp-page-asked-sel"><TextQuote aria-hidden /><span>{a.text}</span></div>)}
      {q.text ? <div className="dlg-asked-bubble"><QuotedWords question={q} turnNo={turnNo} /></div> : null}
    </div>
  );
}

// TurnView is a question and its reply. Under the reply: 复制, and the
// icon to fork a node from the turn (greyed out once the dialogue is
// full); on a reply cut short, why and 重试 (none once the credits ran
// out); a chip for each node forked from it. The main node's first turn is
// the question the analysis stands for and the exploration document.
// forking: the turn is marked as where a new node forks from.
function TurnView({ d, turn: t, first, last, busy, full, forking, selected, turnNo, activeFileId, fileCache, openings, runningNodeIds, onOpenOpening, onRetry, onOpen, onOpenFile, onFork }: {
  d: ExplorationDetail; turn: Turn; first: boolean; last: boolean; busy: boolean; full: boolean;
  forking: boolean; selected: boolean; turnNo: TurnNo; activeFileId: number | null;
  fileCache: MutableRefObject<Map<number, ExplorationFile>>; openings: Array<{ key: string; opening: Opening }>; runningNodeIds: Set<number>; onOpenOpening: (key: string) => void;
  onRetry: (t: Turn) => void; onOpen: (id: number) => void; onOpenFile: (f: TurnFile) => void; onFork: () => void;
}) {
  // what the reply may cite: the sources of its chain (ADR 0013)
  const table = useMemo(() => citationTable(d.nodes, t.id), [d.nodes, t.id]);
  const stop = t.meta.interrupted ? INTERRUPTED[t.meta.interrupted] : null;
  const forks = forksAt(d.nodes, t.id);
  const openingsHere = openings.filter((o) => o.opening.fork === t.id);
  const retriable = !!t.meta.interrupted && t.meta.interrupted !== 'credits_exhausted' && last && !forks.length && !first;
  const replied = first || !!t.reply;
  return (
    <div className={cn('dlg-turn exp-page-turn', forking && 'forking')} data-turn={t.id}>
      <AskedBubble question={first ? { text: d.firstQuestion, attachments: [] } : t.question} turnNo={turnNo} />
      {forking ? <div className="exp-page-here"><GitBranch aria-hidden />从此处岔出{selected ? ' · 已带上一段' : ''}</div> : null}
      {first ? (
        <FirstTurnReply d={d} />
      ) : t.reply ? (
        <div className="dlg-reply prose-wrap">
          <CitedMarkdown text={t.reply} table={table} components={documentParts} />
        </div>
      ) : null}
      {first ? null : <TurnFiles expId={d.id} files={t.files} activeFileId={activeFileId} onOpenFile={onOpenFile} cache={fileCache} />}
      {first ? null : <AnswerLinks d={d} turn={t} />}
      {stop ? (
        <div className={cn('dlg-stop', t.meta.interrupted === 'failed' && 'failed')} role="status">
          <div><b>{stop.title}</b><span>{stop.body}</span></div>
          {retriable ? <button type="button" disabled={busy} onClick={() => onRetry(t)}><RotateCcw />重试</button> : null}
        </div>
      ) : null}
      {replied ? (
        <div className="exp-page-acts">
          {first ? null : <button type="button" aria-label="复制" title="复制" onClick={() => { void navigator.clipboard?.writeText(t.reply); toast.success('已复制'); }}><Copy /></button>}
          <button type="button" className={cn(forking && 'on')} aria-label="从这一轮岔出" title={full ? FULL_TEXT : '从这一轮岔出'} disabled={full || busy} onClick={onFork}><GitBranch /></button>
        </div>
      ) : null}
      <ForkChips forks={forks} openingsHere={openingsHere} runningNodeIds={runningNodeIds} onOpen={onOpen} onOpenOpening={onOpenOpening} />
    </div>
  );
}

// Composer is the box at the foot, lifted over the on-screen keyboard,
// with the credit line: ＋ on its left offers the kinds of node (menu),
// the tags show what the question carries, and blocked says why it cannot
// be sent, in place of the placeholder.
function Composer({ text, onText, busy, stopping, blocked, ready, placeholder, menu, onMenu, menuHead, full, kind, menuDisabled, onKind, tags, onSend, onStop, embedded = false, searchEnabled, toggles }: {
  text: string; onText: (t: string) => void; busy: boolean; stopping: boolean; blocked: string; ready: boolean; placeholder: string;
  menu: boolean; onMenu: (on: boolean) => void; menuHead: string; full: boolean; kind: NewKind | null; menuDisabled?: boolean;
  onKind: (k: NewKind) => void; tags: ReactNode; onSend: () => void; onStop: () => void; embedded?: boolean; searchEnabled?: boolean; toggles?: ReactNode;
}) {
  const keyboard = useKeyboardInset(true);
  const foot = useRef<HTMLDivElement>(null);
  // the kinds go on a tap anywhere else
  useEffect(() => {
    if (!menu) return undefined;
    const away = (e: Event) => { if (!foot.current?.contains(e.target as Node)) onMenu(false); };
    document.addEventListener('pointerdown', away);
    return () => document.removeEventListener('pointerdown', away);
  }, [menu, onMenu]);
  const send = () => { if (ready && !busy) onSend(); };
  return (
    <div
      className="exp-page-foot"
      ref={foot}
      style={keyboard ? { paddingBottom: embedded ? `max(10px, calc(${keyboard}px - var(--bar-h, 0px)))` : keyboard } : undefined}
    >
      {menu ? <KindMenu head={menuHead} full={full} kind={kind} onKind={onKind} /> : null}
      <div className={cn('dlg-box exp-page-box', busy && 'off')}>
        <button type="button" className={cn('exp-page-plus', menu && 'on')} aria-label="开节点" aria-expanded={menu} disabled={menuDisabled} onClick={() => onMenu(!menu)}><Plus /></button>
        <div className="exp-page-field">
          {tags}
          <textarea value={text} rows={1} placeholder={blocked || placeholder} aria-label="接着问"
            onChange={(e) => onText(e.target.value)}
            onKeyDown={(e) => { if (e.key === 'Enter' && !e.shiftKey && !e.nativeEvent.isComposing) { e.preventDefault(); send(); } }} />
        </div>
        {toggles}
        <button type="button" className={cn('dlg-send', busy && 'stop')} aria-label={busy ? '停止生成' : '发送'} title={busy ? '停止生成' : '发送'} disabled={busy ? stopping : !ready} onClick={busy ? onStop : send}>
          {busy ? <Square /> : <ArrowUp />}
        </button>
      </div>
      <CreditLine searchEnabled={searchEnabled} />
    </div>
  );
}
