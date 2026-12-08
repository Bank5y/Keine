import { Fragment, useEffect, useLayoutEffect, useMemo, useRef, useState, type CSSProperties, type MouseEvent, type MutableRefObject, type ReactNode, type RefObject } from 'react';
import { BookOpen, ChevronLeft, Copy, ExternalLink, FileText, FolderInput, GitBranch, Menu, Pencil, Plus, RotateCcw, Square, Telescope, TextQuote, Trash2, X, ArrowUp } from 'lucide-react';
import { toast } from 'sonner';
import { Credit, documentParts, Lookups, Notice, Ticker } from '@/components/analysis-popover';
import { Confirm } from '@/components/confirm';
import { DialogueToggles, useDialogueToggles } from '@/components/dialogue-toggles';
import { ReportView } from '@/components/exploration-report';
import { CitedMarkdown } from '@/components/cited-markdown';
import { MathText } from '@/components/math-text';
import { LazyMarkdown } from '@/components/lazy-markdown';
import { QuotedWords, QuoteField, type FieldHandle, type TurnNo } from '@/components/quote-field';
import { SelectionBar } from '@/components/selection-bar';
import { FilePreviewPane } from '@/components/file-preview-pane';
import { LiveFiles, TurnFiles } from '@/components/turn-files';
import { ApiError } from '@/lib/api';
import { notifyBackgroundRunActivity, setViewingExploration } from '@/lib/background-tasks-store';
import { citationTable, type Cited } from '@/lib/citations';
import {
  askTurn, atEnd, carried, courseLinkItems, paperLinkItems, forkParentId, forksAt, FULL_TEXT, INTERRUPTED, isOpeningLayer, KINDS, mapLayout, MAX_NODES, nextQuestion, noCarry, openingLayerKey, openingName, openNode, pathTo, prune, restack, retryTurn,
  REPORT, rekey, seenBy, settle, spine, stepCarry, turnAt, turnNoIn, withoutNode, NEW_KINDS, type Carry, type CarryEvent, type Ended, type Layer, type NewKind, type Next, type Opening, type Run,
} from '@/lib/dialogue';
import {
  attachSpecificRun, clearRefusedRuns, executeLocalRun, getExplorationRuns, initialReconnect, layerForRun, stepRunsMap, stopExplorationRun, subscribeExplorationRun,
  type DialogueRunSummary, type ReconnectState, type RunsMap,
} from '@/lib/dialogue-runs';
import { deleteNode, getExploration, isFreeExploration, type DialogueNode, type ExplorationDetail, type ExplorationFile, type NodeKind, type Question, type Turn, type TurnFile } from '@/lib/explorations';
import { sourceOfDetail, totalTurns, type OriginLink } from '@/lib/explore-workspace';
import { handoffLivePreview, latestFileForPath, selectPreviewFile, syncPreviewSelection, type PreviewSelection } from '@/lib/file-preview';
import { findLiveFile, type LiveFile } from '@/lib/live-files';
import { goToSection } from '@/lib/papers';
import { readQuestion } from '@/lib/quotes';
import { Link } from '@/lib/router';
import { useUser } from '@/lib/session';
import { cn } from '@/lib/utils';

const SPINE = 56; // the width of each covered layer left showing
const SHOWN = 3; // how many covered layers keep a spine
const MS = 340;

// a turn being answered: on which node, after which turn (or as a node's
// first, or a retry in place), and what was asked
export type Pending = { layer: string; question: Question; run: Run; retry?: number };
// what stopped a question before it ran, shown where it was asked
export type Refused = { layer: string; code: string; message: string };

// useRuns tracks background dialogue runs independently per layer within one
// exploration (#297), so multiple nodes can generate and be stopped independently
// without affecting other nodes.
export function useRuns(expId: number, hooks: {
  onAttach?: (summary: DialogueRunSummary) => void;
  onSettled?: (summary: DialogueRunSummary, result: unknown, layer: string) => void;
  onReload?: (fresh: ExplorationDetail, layer: string) => void;
  onNoActiveRuns?: () => void;
} = {}, initialRun?: DialogueRunSummary | null) {
  const [runs, setRuns] = useState<RunsMap>({});
  const runsRef = useRef<RunsMap>(runs);
  runsRef.current = runs;
  const hooksRef = useRef(hooks);
  hooksRef.current = hooks;
  const initialRunRef = useRef(initialRun);
  initialRunRef.current = initialRun;
  const abortsRef = useRef<Map<string, AbortController>>(new Map());
  const pendingStopsRef = useRef<Set<string>>(new Set());

  const dispatchFor = (layer: string, e: Parameters<typeof stepRunsMap>[2]) => {
    const nextMap = stepRunsMap(runsRef.current, layer, e);
    runsRef.current = nextMap;
    setRuns(nextMap);
    return nextMap[layer] ?? initialReconnect;
  };

  const reconnectDeps = (layer: string, ac: AbortController, opts?: { initialRunId?: string; allowAttach?: boolean }) => {
    let attached = false;
    return {
      signal: ac.signal,
      dispatch: (e: Parameters<typeof stepRunsMap>[2]) => dispatchFor(layer, e),
      getRun: async () => {
        const active = await getExplorationRuns(expId);
        const cur = runsRef.current[layer];
        const rid = (cur && 'runId' in cur ? cur.runId : undefined) ?? opts?.initialRunId;
        if (rid) return active.find((r) => r.id === rid) ?? null;
        return active.find((r) => layerForRun(r).layer === layer) ?? null;
      },
      subscribe: (on: Parameters<typeof subscribeExplorationRun>[1], signal: AbortSignal) => {
        const cur = runsRef.current[layer];
        const rid = (cur && 'runId' in cur ? cur.runId : undefined) ?? opts?.initialRunId;
        return subscribeExplorationRun(expId, on, signal, rid);
      },
      reload: () => getExploration(expId),
      onAttach: (summary: DialogueRunSummary) => {
        if (opts?.allowAttach && !attached) {
          attached = true;
          hooksRef.current.onAttach?.(summary);
        }
      },
      onSettled: (summary: DialogueRunSummary, result: unknown) => hooksRef.current.onSettled?.(summary, result, layer),
      onReload: (fresh: ExplorationDetail) => hooksRef.current.onReload?.(fresh, layer),
    };
  };

  const sendStop = async (runId?: string) => {
    try {
      await stopExplorationRun(expId, runId);
      notifyBackgroundRunActivity();
    } catch (e) {
      if (e instanceof ApiError && e.code === 'run_not_found') return;
      toast.error(e instanceof ApiError ? e.message : '停止失败，请稍后再试');
    }
  };

  // On mount (or exploration switch), attach to all active background runs.
  useEffect(() => {
    const aborts = abortsRef.current;
    const pendingStops = pendingStopsRef.current;
    for (const ac of aborts.values()) ac.abort();
    aborts.clear();
    pendingStops.clear();
    runsRef.current = {};
    setRuns({});

    const mountAc = new AbortController();
    const attachRun = (r: DialogueRunSummary) => {
      const target = layerForRun(r);
      const existing = runsRef.current[target.layer];
      if (existing && (existing.phase === 'streaming' || existing.phase === 'reconnecting')) return;
      const ac = new AbortController();
      aborts.set(target.layer, ac);
      void attachSpecificRun(r, reconnectDeps(target.layer, ac, { initialRunId: r.id, allowAttach: true })).finally(() => {
        if (aborts.get(target.layer) === ac) aborts.delete(target.layer);
        pendingStops.delete(target.layer);
      });
    };
    const handedOff = initialRunRef.current;
    let attachedAny = false;
    if (handedOff && handedOff.explorationId === expId && handedOff.status === 'running') {
      attachedAny = true;
      attachRun(handedOff);
    }
    void getExplorationRuns(expId).then((active) => {
      if (mountAc.signal.aborted) return;
      for (const r of active) {
        if (r.status !== 'running') continue;
        attachedAny = true;
        attachRun(r);
      }
      if (!attachedAny) hooksRef.current.onNoActiveRuns?.();
    }).catch(() => {});

    return () => {
      mountAc.abort();
      for (const ac of aborts.values()) ac.abort();
      aborts.clear();
      pendingStops.clear();
    };
  }, [expId]); // eslint-disable-line react-hooks/exhaustive-deps

  const go = async (
    layer: string,
    question: Question,
    start: (on: (e: any) => void, signal: AbortSignal) => Promise<Ended>,
    opts?: { retry?: number; opening?: Opening },
  ) => {
    abortsRef.current.get(layer)?.abort();
    const ac = new AbortController();
    abortsRef.current.set(layer, ac);
    pendingStopsRef.current.delete(layer);
    try {
      return await executeLocalRun({
        ...reconnectDeps(layer, ac),
        layer,
        question,
        retry: opts?.retry,
        opening: opts?.opening,
        start,
        onActivity: notifyBackgroundRunActivity,
        onRunId: (runId) => {
          if (pendingStopsRef.current.delete(layer)) {
            void sendStop(runId);
          }
        },
      });
    } finally {
      if (abortsRef.current.get(layer) === ac) abortsRef.current.delete(layer);
      pendingStopsRef.current.delete(layer);
    }
  };

  const stop = async (layer: string) => {
    const cur = runsRef.current[layer];
    if (!cur || (cur.phase !== 'streaming' && cur.phase !== 'reconnecting')) return;
    dispatchFor(layer, { type: 'stop_requested' });
    if (cur.runId) {
      await sendStop(cur.runId);
    } else {
      pendingStopsRef.current.add(layer);
    }
  };

  const setRefused = (layer: string, val: Refused | null) => {
    const nextMap = val
      ? { ...runsRef.current, [layer]: { phase: 'refused' as const, layer: val.layer, code: val.code, message: val.message } }
      : clearRefusedRuns(runsRef.current, layer);
    runsRef.current = nextMap;
    setRuns(nextMap);
  };

  const clearRefused = (layer?: string) => {
    const nextMap = clearRefusedRuns(runsRef.current, layer);
    if (nextMap === runsRef.current) return;
    runsRef.current = nextMap;
    setRuns(nextMap);
  };

  const pendingFor = (layer: string): Pending | null => {
    const s = runs[layer];
    if (s && (s.phase === 'streaming' || s.phase === 'reconnecting')) {
      return { layer: s.layer, question: s.question, run: s.run, retry: s.retry };
    }
    return null;
  };

  const refusedFor = (layer: string): Refused | null => {
    const s = runs[layer];
    if (s && s.phase === 'refused') {
      return { layer: s.layer, code: s.code, message: s.message };
    }
    return null;
  };

  const stoppingFor = (layer: string): boolean => {
    const s = runs[layer];
    return !!(s && (s.phase === 'streaming' || s.phase === 'reconnecting') && s.stopping);
  };

  const activeStates = Object.values(runs).filter(
    (s): s is Extract<ReconnectState, { phase: 'streaming' | 'reconnecting' }> =>
      s.phase === 'streaming' || s.phase === 'reconnecting',
  );
  const anyPending = activeStates.length > 0;
  const openings = activeStates
    .filter((s): s is typeof s & { opening: Opening } => !!s.opening)
    .map((s) => ({ key: s.layer, opening: s.opening }));
  const runningNodeIds = new Set<number>();
  for (const s of activeStates) {
    if (!s.opening) {
      const nid = Number(s.layer);
      if (Number.isFinite(nid) && nid > 0) runningNodeIds.add(nid);
    }
  }

  return { pendingFor, refusedFor, stoppingFor, anyPending, openings, runningNodeIds, setRefused, clearRefused, go, stop };
}

const reduced = () => window.matchMedia('(prefers-reduced-motion: reduce)').matches;

// ExplorationDialogue is the level-2 zoom (#136, #137): the exploration
// dialogue as a stack of drawers. The current node's path is the stack:
// a node's chip under the turn it forked from pushes its drawer in from
// the right, ‹ or Esc pops it. Each node's box opens a node of the kind
// picked with its ＋, from the turn marked, as a narrow screen's does: its
// drawer comes in as the question goes, the reply streaming in there, and
// is the node's once it is kept. Covered layers keep a spine on the left,
// three at most, older ones sliding off; the header's path reaches every
// one. A read-only map of the whole tree sits on the right.
export function ExplorationDialogue({
  detail: d, initialNodeId, initialRun, embedded = false, originLink, onDetail, onClose, onRename, onMove, onDelete, onPreviewOpenChange, escTaken,
}: {
  detail: ExplorationDetail; initialNodeId?: number; initialRun?: DialogueRunSummary | null;
  embedded?: boolean; originLink?: OriginLink | null;
  onDetail: (d: ExplorationDetail) => void; onClose?: () => void;
  onRename?: () => void; onMove?: () => void; onDelete?: () => void; onPreviewOpenChange?: (open: boolean) => void;
  escTaken?: MutableRefObject<() => boolean>;
}) {
  const main = d.nodes.find((n) => n.kind === 'main')!;
  const free = isFreeExploration(d);
  const [current, setCurrent] = useState(() => (initialNodeId && d.nodes.some((n) => n.id === initialNodeId) ? initialNodeId : main.id));
  useEffect(() => {
    setViewingExploration(d.id);
    return () => { setViewingExploration(null); };
  }, [d.id]);
  const detailRef = useRef(d);
  detailRef.current = d;
  const applyDetail = (fn: (cur: ExplorationDetail) => ExplorationDetail) => {
    const next = fn(detailRef.current);
    detailRef.current = next;
    onDetail(next);
  };
  const [deleting, setDeleting] = useState<DialogueNode | null>(null);
  // the report's drawer is open over the node (#160)
  const [reporting, setReporting] = useState(false);
  // side preview pane for workspace files (#296) and live Canvas file streaming
  const fileCache = useRef<Map<number, ExplorationFile>>(new Map());
  const [preview, setPreview] = useState<PreviewSelection | null>(null);
  const [livePreview, setLivePreview] = useState<{ layer: string; key: string; path: string } | null>(null);
  const livePreviewRef = useRef(livePreview);
  livePreviewRef.current = livePreview;
  const lastLiveFilesRef = useRef<Map<string, LiveFile[]>>(new Map());
  const [previewFull, setPreviewFull] = useState(false);
  const onPreviewOpenChangeRef = useRef(onPreviewOpenChange);
  onPreviewOpenChangeRef.current = onPreviewOpenChange;
  // nodes being opened: each has its own drawer key; lastOpenings keeps the
  // opening metadata while its drawer slides away, and whether the reader stayed
  // at the reply's end, for where the node opens
  const [viewingOpeningKey, setViewingOpeningKey] = useState<string | null>(null);
  const viewingOpeningKeyRef = useRef<string | null>(null);
  viewingOpeningKeyRef.current = viewingOpeningKey;
  const lastOpenings = useRef<Map<string, Opening>>(new Map());
  const openingSeq = useRef(0);
  const openingFollow = useRef(true);
  const [kept, setKept] = useState<{ id: number; atEnd: boolean } | null>(null);
  const initialNodeIdRef = useRef(initialNodeId);
  initialNodeIdRef.current = initialNodeId;
  const didInitialFocus = useRef(false);
  useEffect(() => {
    didInitialFocus.current = false;
    setCurrent(initialNodeId && d.nodes.some((n) => n.id === initialNodeId) ? initialNodeId : main.id);
    setViewingOpeningKey(null);
    setReporting(false);
    setPreview(null);
    setLivePreview(null);
    setPreviewFull(false);
    lastLiveFilesRef.current.clear();
  }, [d.id]); // eslint-disable-line react-hooks/exhaustive-deps
  useEffect(() => {
    if (initialNodeId && d.nodes.some((n) => n.id === initialNodeId)) {
      setViewingOpeningKey(null);
      setReporting(false);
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
        lastOpenings.current.set(target.layer, target.opening);
        setReporting(false);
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
            setKept({ id: n.id, atEnd: openingFollow.current });
            setLayers((l) => rekey(l, layer, String(n.id)));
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
  for (const item of openings) lastOpenings.current.set(item.key, item.opening);
  const activeOpening = viewingOpeningKey ? openings.find((o) => o.key === viewingOpeningKey) ?? null : null;

  // the node shown may be gone (deleted with its parent)
  const node = d.nodes.find((n) => n.id === current) ?? main;
  const activeLayerKey = activeOpening ? activeOpening.key : String(node.id);
  const activePending = pendingFor(activeLayerKey);
  const activeLayerFiles = activePending?.run.files ?? EMPTY_LIVE_FILES;
  if (activePending && activePending.run.files.length > 0) {
    lastLiveFilesRef.current.set(activeLayerKey, activePending.run.files);
  }

  useEffect(() => {
    setPreview((cur) => syncPreviewSelection(cur, d.nodes, node.id));
  }, [d.nodes, node.id]);

  // Keep livePreview path synced as soon as path decodes, and clear stale
  // livePreview if its run ended without saving or the reader switched layers.
  useEffect(() => {
    if (!livePreview) return;
    if (livePreview.layer !== activeLayerKey || !activePending) {
      setLivePreview(null);
      return;
    }
    const matched = findLiveFile(activeLayerFiles, livePreview.key) ?? findLiveFile(activeLayerFiles, livePreview.path);
    if (matched && (matched.key !== livePreview.key || matched.path !== livePreview.path)) {
      setLivePreview((cur) => (cur && cur.layer === activeLayerKey ? { ...cur, key: matched.key, path: matched.path } : cur));
    }
  }, [livePreview, activeLayerKey, activePending, activeLayerFiles]);

  const openFile = (f: TurnFile) => {
    setLivePreview(null);
    setPreview(selectPreviewFile(d.nodes, node.id, f));
  };
  const openLiveFile = (f: LiveFile) => {
    setPreview(null);
    setLivePreview({ layer: activeLayerKey, key: f.key, path: f.path });
  };
  const closePreview = () => {
    setPreview(null);
    setLivePreview(null);
    setPreviewFull(false);
  };

  // Resolve what FilePreviewPane renders: either a saved TurnFile (overlaid
  // with live progress if followLatest matches a streaming file of the same
  // path), or a live Canvas file (paired with any existing snapshot of the same
  // path so edit_file / overwrite can render previous preview beneath shimmer).
  const activeLiveForPane = livePreview && livePreview.layer === activeLayerKey
    ? (findLiveFile(activeLayerFiles, livePreview.key) ?? findLiveFile(activeLayerFiles, livePreview.path))
    : (preview && preview.followLatest ? findLiveFile(activeLayerFiles, preview.file.path) : null);
  const paneSavedFile = preview?.file
    ?? (activeLiveForPane?.path ? latestFileForPath(d.nodes, node.id, activeLiveForPane.path) : null);
  const previewOpen = paneSavedFile != null || activeLiveForPane != null;
  useEffect(() => {
    onPreviewOpenChangeRef.current?.(previewOpen);
  }, [previewOpen]);
  const latestPreview = preview ? latestFileForPath(d.nodes, node.id, preview.file.path) : null;
  const previewIsHistorical = !!(preview && latestPreview && latestPreview.id !== preview.file.id);
  const activeLiveFileKey = activeLiveForPane?.key ?? null;
  const want = [...pathTo(d.nodes, node.id).map((n) => String(n.id)), ...(activeOpening ? [activeOpening.key] : []), ...(reporting ? [REPORT] : [])];
  const [layers, setLayers] = useState<Layer[]>(() => want.map((key) => ({ key, phase: 'in' })));
  const key = want.join('/');
  useEffect(() => {
    setLayers((cur) => restack(cur, want));
    if (reduced()) { setLayers((cur) => prune(settle(cur))); return undefined; }
    const raf = requestAnimationFrame(() => requestAnimationFrame(() => setLayers(settle)));
    const t = window.setTimeout(() => setLayers(prune), MS + 40);
    return () => { cancelAnimationFrame(raf); window.clearTimeout(t); };
  }, [key]); // eslint-disable-line react-hooks/exhaustive-deps

  // reader can navigate to any existing node even while multiple nodes generate
  // in the background; opening drawers stay reachable from their fork turn chips
  const open = (id: number) => { setViewingOpeningKey(null); setReporting(false); clearRefused(); setCurrent(id); };
  const openOpening = (openingKey: string) => {
    const found = openings.find((o) => o.key === openingKey);
    if (!found) return;
    const pid = forkParentId(d.nodes, found.opening.fork);
    if (pid != null) setCurrent(pid);
    setReporting(false);
    clearRefused();
    setViewingOpeningKey(found.key);
  };
  const pop = () => {
    if (previewFull) { setPreviewFull(false); return true; }
    if (preview || livePreview) { closePreview(); return true; }
    if (reporting) { setReporting(false); return true; }
    if (viewingOpeningKey) { setViewingOpeningKey(null); return true; }
    if (node.parentId != null) { open(node.parentId); return true; }
    return false;
  };
  if (escTaken) escTaken.current = () => pop();
  useEffect(() => {
    if (!embedded) return undefined;
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape' && !e.defaultPrevented && pop()) {
        e.preventDefault();
      }
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  });

  const { togglePrefs, updateTogglePrefs, followupCap, effectiveToggles } = useDialogueToggles();

  // what a node's box sends: on in the node, or a new node, opened only
  // now its first question goes, and gone to once it is kept
  const send = async (at: DialogueNode, next: Next) => {
    if (next.to === 'turn') {
      const layer = String(at.id);
      const t = await go(layer, next.question, (on, s) => askTurn(d.id, next.after, next.question, on, s, effectiveToggles));
      if (t) {
        const turn = t as Turn;
        const nextDetail = withTurn(detailRef.current, at.id, turn);
        applyDetail(() => nextDetail);
        settleLiveFiles(layer, turn.files, nextDetail, at.id);
      } else {
        settleLiveFiles(layer, undefined, detailRef.current, at.id);
      }
      return;
    }
    if (next.to !== 'node') return;
    const layer = openingLayerKey(`local-${++openingSeq.current}`);
    const nextOpening: Opening = { kind: next.kind, fork: next.fork };
    lastOpenings.current.set(layer, nextOpening);
    setReporting(false);
    setViewingOpeningKey(layer);
    const n = await go(layer, next.question, (on, s) => openNode(d.id, next.fork, next.kind, next.question, on, s, effectiveToggles), { opening: nextOpening });
    const stillViewing = viewingOpeningKeyRef.current === layer;
    if (!n) {
      if (stillViewing) setViewingOpeningKey(null);
      settleLiveFiles(layer, undefined, detailRef.current, at.id);
      const r = refusedFor(layer);
      if (r) {
        clearRefused(layer);
        // nothing kept: back in the node it was asked from, saying why
        setRefused(String(at.id), { ...r, layer: String(at.id) });
      }
      return;
    }
    const savedNode = n as DialogueNode;
    const id = savedNode.id;
    const nextDetail = withNode(detailRef.current, savedNode);
    applyDetail(() => nextDetail);
    settleLiveFiles(layer, savedNode.turns[0]?.files, nextDetail, id);
    if (stillViewing) {
      setViewingOpeningKey(null);
      setKept({ id, atEnd: openingFollow.current });
      setLayers((l) => rekey(l, layer, String(id)));
      setCurrent(id);
    }
  };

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

  const removeNode = async () => {
    if (!deleting) return;
    try {
      await deleteNode(d.id, deleting.id);
    } catch (e) {
      toast.error(e instanceof ApiError ? e.message : '删除失败，请稍后再试');
      return;
    }
    if (deleting.parentId != null) setCurrent(deleting.parentId);
    applyDetail((cur) => ({ ...cur, nodes: withoutNode(cur.nodes, deleting.id) }));
    setDeleting(null);
  };

  const live = layers.filter((l) => l.phase !== 'leave');
  const count = d.nodes.length - 1;
  const hasTurns = totalTurns(d) > 0;
  return (
    <div className={cn('dlg', embedded && 'dlg-embedded')}>
      <header className="dlg-head">
        {embedded ? (
          <div className="dlg-head-ident">
            <Telescope className="dlg-head-ico" aria-hidden />
            <h2 className="dlg-head-name" title={d.title}><MathText text={d.title} /></h2>
            {free ? (
              <span className="exp-ws-badge free">{d.projectName || '默认'}</span>
            ) : originLink ? (
              <span className="exp-ws-badge" title={originLink.context}>{originLink.context}</span>
            ) : null}
          </div>
        ) : (
          <>
            <Telescope aria-hidden />
            <span className="dlg-head-title">展开探索</span>
            <span className="dlg-head-sub">· <MathText text={d.title} /></span>
          </>
        )}
        <Crumbs nodes={d.nodes} current={node.id} opening={activeOpening?.opening.kind ?? null} onOpen={open} />
        <span className="dlg-head-count">节点 {count}</span>
        {embedded && originLink ? (
          <Link href={originLink.href} className="dlg-head-origin" title={`前往：${originLink.context}`}>
            <ExternalLink aria-hidden /><span>{originLink.label}</span>
          </Link>
        ) : null}
        <button type="button" className={cn('dlg-head-report', reporting && 'on')} disabled={anyPending || !hasTurns} aria-pressed={reporting}
          title={anyPending ? '所有节点回答完以后才能生成' : !hasTurns ? '第一轮回答完成后才能生成' : '把整棵对话树整理成一份文档'}
          aria-label="生成探索报告" onClick={() => { clearRefused(); setReporting(true); }}><FileText /><span>生成探索报告</span></button>
        {embedded && free && onRename ? (
          <button type="button" className="dlg-head-icon" aria-label="重命名探索" title="重命名" onClick={onRename}><Pencil /></button>
        ) : null}
        {embedded && free && onMove ? (
          <button type="button" className="dlg-head-icon" aria-label="移动到项目" title="移动到项目" onClick={onMove}><FolderInput /></button>
        ) : null}
        {embedded && onDelete ? (
          <button type="button" className="dlg-head-icon del" aria-label="删除探索" title="删除探索" onClick={onDelete}><Trash2 /></button>
        ) : null}
        {!embedded && onClose ? (
          <button type="button" className="dlg-close" aria-label="关闭" onClick={onClose}><X /></button>
        ) : null}
      </header>
      <div className="dlg-body">
        <div className="dlg-stack">
          {layers.map((l) => {
            const i = live.indexOf(l);
            const at = l.phase === 'leave' ? { left: Math.min(live.length - 1, SHOWN) * SPINE, covered: false, gone: false } : spine(i, live.length, SPINE, SHOWN);
            const openingLayer = isOpeningLayer(l.key);
            const n = l.key === REPORT || openingLayer ? null : d.nodes.find((x) => String(x.id) === l.key) ?? null;
            if (l.key !== REPORT && !openingLayer && !n) return null;
            const placed = { left: at.left, zIndex: l.phase === 'leave' ? 99 : i, ['--gone' as string]: `${-SPINE * Math.max(live.length - 1 - i - SHOWN, 0)}px` };
            const layerOpening = openingLayer ? (openings.find((o) => o.key === l.key)?.opening ?? lastOpenings.current.get(l.key) ?? null) : null;
            const nodePending = pendingFor(l.key);
            return (
              <Fragment key={l.key}>
                {/* a covered layer is inert; its spine, drawn over it, stays usable */}
                <section className={cn('dlg-layer', i > 0 || l.phase === 'leave' ? 'drawer' : 'base', `phase-${l.phase}`, at.gone && 'gone')}
                  style={placed} inert={at.covered || l.phase === 'leave' || undefined}>
                  <div className={cn('dlg-layer-inner', at.covered && 'covered')}>
                    {l.key === REPORT ? (
                      <ReportView exp={d.id} onBack={() => setReporting(false)} />
                    ) : openingLayer ? (
                      layerOpening ? <OpeningView d={d} opening={layerOpening} pending={nodePending} leaving={l.phase === 'leave'} stopping={stoppingFor(l.key)} activeLiveFileKey={l.key === activeLayerKey ? activeLiveFileKey : null} onOpenLiveFile={openLiveFile} onStop={() => void stop(l.key)} onBack={() => setViewingOpeningKey(null)} follow={openingFollow} /> : null
                    ) : n ? (
                      <NodeView d={d} node={n} embedded={embedded} pending={nodePending} refused={refusedFor(l.key)}
                        busy={!!nodePending} stopping={stoppingFor(l.key)} atEndFirst={kept?.id === n.id && kept.atEnd} activeFileId={preview?.file.id ?? null} activeLiveFileKey={l.key === activeLayerKey ? activeLiveFileKey : null} fileCache={fileCache}
                        openings={openings} runningNodeIds={runningNodeIds} onOpenOpening={openOpening}
                        onOpen={open} onSend={(next) => void send(n, next)} onStop={() => void stop(l.key)} onRetry={(t) => void retry(n.id, t)}
                        onBack={pop} onDelete={() => setDeleting(n)} onOpenFile={openFile} onOpenLiveFile={openLiveFile}
                        searchEnabled={effectiveToggles.webSearch}
                        toggles={<DialogueToggles prefs={togglePrefs} capability={followupCap} disabled={!!nodePending} onChange={updateTogglePrefs} />} />
                    ) : null}
                  </div>
                </section>
                <Spine node={n} shown={at.covered && !at.gone} gone={at.gone} style={placed} onClick={() => (n ? open(n.id) : undefined)} />
              </Fragment>
            );
          })}
        </div>
        <FilePreviewPane
          expId={d.id}
          file={paneSavedFile}
          liveFile={activeLiveForPane}
          isHistorical={previewIsHistorical}
          onJumpLatest={latestPreview ? () => setPreview({ file: latestPreview, followLatest: true }) : undefined}
          mode="side"
          fullscreen={previewFull}
          onFullscreenChange={setPreviewFull}
          onClose={closePreview}
          cache={fileCache}
        />
        <NodeMap nodes={d.nodes} current={node.id} />
      </div>
      <Confirm open={!!deleting} title={deleting ? `删除节点「${deleting.name}」？` : ''} confirm="删除" onConfirm={removeNode} onClose={() => setDeleting(null)}>
        {deleting ? deleteText(d.nodes, deleting) : null}
      </Confirm>
    </div>
  );
}

// withNode appends n unless a node with n.id is already present.
export function withNode(d: ExplorationDetail, n: DialogueNode): ExplorationDetail {
  return d.nodes.some((x) => x.id === n.id) ? d : { ...d, nodes: [...d.nodes, n] };
}

// withTurn puts a kept turn into its node: in place of one with its ID
// (a retry), or after the others.
export function withTurn(d: ExplorationDetail, nodeId: number, t: Turn): ExplorationDetail {
  return {
    ...d,
    nodes: d.nodes.map((n) => {
      if (n.id !== nodeId) return n;
      const i = n.turns.findIndex((x) => x.id === t.id);
      return { ...n, turns: i >= 0 ? n.turns.map((x) => (x.id === t.id ? t : x)) : [...n.turns, t] };
    }),
  };
}

export function deleteText(nodes: DialogueNode[], n: DialogueNode) {
  let under = 0;
  const walk = (id: number) => nodes.filter((x) => x.parentId === id).forEach((x) => { under++; walk(x.id); });
  walk(n.id);
  return under ? `它下面的 ${under} 个节点会一起删除，无法恢复。` : '这个节点的对话会一起删除，无法恢复。';
}

// ---- pieces ----

// a node as the reader names it: the main node is 主节点, others by name
export const nameOf = (n: DialogueNode) => (n.kind === 'main' ? '主节点' : n.name);

export function Dot({ kind }: { kind: NodeKind }) {
  return <span className={cn('dlg-dot', `kind-${kind}`)} aria-hidden />;
}

// Spine is a covered layer's edge: its kind and its name standing on the
// left; a press pops everything above it. It fades: the tint first, then
// the dot and the name a beat later.
function Spine({ node, shown, gone, style, onClick }: { node: DialogueNode | null; shown: boolean; gone: boolean; style: CSSProperties; onClick: () => void }) {
  return (
    <button type="button" className={cn('dlg-spine', `kind-${node?.kind ?? 'child'}`, shown && 'shown', gone && 'gone')} tabIndex={shown ? 0 : -1} style={style}
      title={node ? `回到「${nameOf(node)}」` : undefined} onClick={onClick} aria-hidden={!shown}>
      <span className="dlg-spine-tint" />
      <span className="dlg-spine-label"><Dot kind={node?.kind ?? 'child'} /><span>{node ? nameOf(node) : '新节点'}</span></span>
    </button>
  );
}

// Crumbs is the whole path in the header, the layers gone off the left
// too; a step with siblings lists them.
function Crumbs({ nodes, current, opening, onOpen }: { nodes: DialogueNode[]; current: number; opening: NewKind | null; onOpen: (id: number) => void }) {
  const p = pathTo(nodes, current);
  const [sib, setSib] = useState<number | null>(null);
  if (p.length < 2 && !opening) return <span className="dlg-crumbs" />;
  return (
    <nav className="dlg-crumbs" aria-label="节点路径">
      {p.map((n, i) => {
        const sibs = n.parentId == null ? [] : nodes.filter((x) => x.parentId === n.parentId);
        const last = i === p.length - 1 && !opening;
        return (
          <span key={n.id} className="dlg-crumb">
            {i ? <span className="dlg-crumb-sep">›</span> : null}
            <button type="button" className={cn('dlg-crumb-btn', last && 'current', `kind-${n.kind}`)} onClick={() => onOpen(n.id)}>
              <Dot kind={n.kind} /><span>{nameOf(n)}</span>
            </button>
            {sibs.length > 1 ? <button type="button" className="dlg-crumb-more" aria-label="同级节点" onClick={() => setSib(sib === n.id ? null : n.id)}>▾</button> : null}
            {sib === n.id ? (
              <div className="dlg-menu dlg-crumb-menu">
                {sibs.map((x) => <button type="button" key={x.id} className={cn(x.id === n.id && 'current')} onClick={() => { setSib(null); onOpen(x.id); }}><Dot kind={x.kind} />{x.name}</button>)}
              </div>
            ) : null}
          </span>
        );
      })}
      {opening ? <span className="dlg-crumb"><span className="dlg-crumb-sep">›</span><span className={cn('dlg-crumb-btn current', `kind-${opening}`)}><Dot kind={opening} /><span>{openingName(opening)}</span></span></span> : null}
    </nav>
  );
}

// OpeningHead says what a node being opened is and where it forks.
export function OpeningHead({ d, opening }: { d: ExplorationDetail; opening: Opening }) {
  const at = turnAt(d.nodes, opening.fork);
  const from = at ? (at.node.kind === 'main' ? '主节点' : `「${at.node.name}」`) : '';
  return <div className="dlg-forkhead-title"><Dot kind={opening.kind} /><b>{openingName(opening.kind)}</b><span>从{from}第 {(at?.index ?? 0) + 1} 轮岔出</span></div>;
}

// OpeningView is the drawer of a node being opened: what it is, its
// first question being answered, and the same composer with Stop icon.
function OpeningView({ d, opening, pending, leaving, stopping, activeLiveFileKey, onOpenLiveFile, onStop, onBack, follow }: {
  d: ExplorationDetail; opening: Opening; pending: Pending | null; leaving?: boolean; stopping: boolean; activeLiveFileKey?: string | null; onOpenLiveFile?: (f: LiveFile) => void; onStop: () => void; onBack: () => void; follow: MutableRefObject<boolean>;
}) {
  const scroller = useRef<HTMLDivElement>(null);
  const field = useRef<FieldHandle>(null);
  const { onScroll } = useFollow(scroller, pending, null, follow);
  const turnNo = turnNoIn(d.nodes);
  const at = turnAt(d.nodes, opening.fork);
  const fromName = at ? nameOf(at.node) : '主节点';
  return (
    <div className="dlg-node">
      <div className="dlg-node-bar">
        <button type="button" className="dlg-back" onClick={onBack}><ChevronLeft />{fromName}</button>
      </div>
      <div className="dlg-scroll" ref={scroller} onScroll={onScroll}>
        <div className="dlg-col">
          <div className="dlg-forkhead"><OpeningHead d={d} opening={opening} /></div>
          {pending ? <Asking paper={!!d.paperId} question={pending.question} run={pending.run} kind={opening.kind} turnNo={turnNo} activeLiveFileKey={activeLiveFileKey} onOpenLiveFile={onOpenLiveFile} /> : null}
        </div>
      </div>
      <Composer
        field={field}
        busy={!!pending || !!leaving}
        stopping={stopping || !pending}
        blocked=""
        ready={false}
        placeholder="接着问…（选中回复里的文字可以引用）"
        turnNo={turnNo}
        menu={false}
        onMenu={() => {}}
        menuHead=""
        full={d.nodes.length >= MAX_NODES}
        kind={null}
        menuDisabled
        tags={null}
        onKind={() => {}}
        onChange={() => {}}
        onSend={() => {}}
        onStop={onStop}
      />
    </div>
  );
}

// useFollow keeps a scroller at its end as a reply streams in (and as
// grown changes), while the reader stays there; one who scrolled up is
// left where they are until they scroll back down. follow, when given,
// is where whether they stay is kept. It returns the scroller's onScroll
// and follow.
export function useFollow(scroller: RefObject<HTMLDivElement | null>, pending: Pending | null, grown: unknown, kept?: MutableRefObject<boolean>) {
  const own = useRef(true);
  const follow = kept ?? own;
  const running = !!pending;
  // a new run starts at the end
  useLayoutEffect(() => { if (running) follow.current = true; }, [running, follow]);
  useLayoutEffect(() => {
    const el = scroller.current;
    if (el && pending && follow.current) el.scrollTop = el.scrollHeight;
  }, [pending?.run.text, pending?.run.activities.length, pending?.run.files, pending?.run.thinking, pending?.run.linking, grown]); // eslint-disable-line react-hooks/exhaustive-deps
  return { onScroll: () => { const el = scroller.current; if (el) follow.current = atEnd(el); }, follow };
}

// NodeView is one node's drawer: the way back, where it forked, its turns
// (with the nodes opened on each), a turn being answered, and the box to
// ask the next question. The box is the node's own, kept while the reader
// is in a node above it: what is typed (the passages quoted from replies
// among the words), the kind of node to open with it and the turn marked.
function NodeView({ d, node, embedded, pending, refused, busy, stopping, atEndFirst, activeFileId, activeLiveFileKey, fileCache, openings, runningNodeIds, onOpenOpening, onOpen, onSend, onStop, onRetry, onBack, onDelete, onOpenFile, onOpenLiveFile, searchEnabled, toggles }: {
  d: ExplorationDetail; node: DialogueNode; embedded?: boolean; pending: Pending | null; refused: Refused | null; busy: boolean; stopping: boolean;
  // a node just opened from a reply the reader followed to its end opens at its end
  atEndFirst: boolean;
  activeFileId: number | null;
  activeLiveFileKey: string | null;
  fileCache: MutableRefObject<Map<number, ExplorationFile>>;
  openings: Array<{ key: string; opening: Opening }>;
  runningNodeIds: Set<number>;
  onOpenOpening: (key: string) => void;
  onOpen: (id: number) => void; onSend: (next: Next) => void; onStop: () => void; onRetry: (t: Turn) => void;
  onBack: () => boolean; onDelete: () => void; onOpenFile: (f: TurnFile) => void; onOpenLiveFile: (f: LiveFile) => void;
  searchEnabled?: boolean;
  toggles?: ReactNode;
}) {
  const free = isFreeExploration(d);
  const hint = carried(node, sourceOfDetail(d));
  const parent = node.parentId == null ? null : d.nodes.find((n) => n.id === node.parentId) ?? null;
  const scroller = useRef<HTMLDivElement>(null);
  const field = useRef<FieldHandle>(null);
  const [carry, setCarry] = useState<Carry>(noCarry);
  const [asked, setAsked] = useState<Question>(NOTHING);
  const [menu, setMenu] = useState(false);
  const carryDo = (e: CarryEvent) => setCarry((c) => stepCarry(c, e));
  const { onScroll } = useFollow(scroller, pending, node.turns.length);
  useLayoutEffect(() => {
    const el = scroller.current;
    if (el && atEndFirst) el.scrollTop = el.scrollHeight;
  }, []); // eslint-disable-line react-hooks/exhaustive-deps

  const full = d.nodes.length >= MAX_NODES;
  const next = nextQuestion(node, d.nodes, carry, asked);
  const tooLong = next.to === 'turn' && refused?.code === 'context_too_long' ? '这个节点已经太长，从更早的一轮开节点继续' : '';
  const blocked = next.to === 'none' ? next.reason : tooLong;
  const submit = () => {
    if (busy || next.to === 'none' || tooLong) return;
    field.current?.clear();
    carryDo({ type: 'sent' });
    setMenu(false);
    onSend(next);
  };
  const last = node.turns[node.turns.length - 1];
  // the turn a new node would fork from, marked in the dialogue and shown
  // as a tag: the turn marked, else (a kind picked) where it will fork
  const forkAt = carry.fork ?? (carry.kind ? asked.attachments.find((a) => a.turn != null)?.turn ?? last?.id ?? null : null);
  const turnNo: TurnNo = turnNoIn(d.nodes);
  return (
    <div className="dlg-node">
      {parent ? (
        <div className="dlg-node-bar">
          <button type="button" className="dlg-back" onClick={onBack}><ChevronLeft />{parent.kind === 'main' ? '主节点' : parent.name}</button>
          <span className="grow" />
          <button type="button" className="dlg-node-delete" onClick={onDelete}><Trash2 />删除节点</button>
        </div>
      ) : null}
      <div className="dlg-scroll" ref={scroller} onScroll={onScroll}>
        <div className="dlg-col">
          {embedded && !free && node.kind === 'main' && d.quote ? (
            <blockquote className="exp-page-quote"><MathText text={d.quote} /></blockquote>
          ) : null}
          {hint ? <p className="dlg-carried">{hint}</p> : null}
          {parent ? <ForkHead d={d} node={node} /> : null}
          {node.turns.map((t, i) => (
            pending?.retry === t.id ? <Asking paper={!!d.paperId} key={t.id} question={pending.question} run={pending.run} kind={node.kind} turnNo={turnNo} activeLiveFileKey={activeLiveFileKey} onOpenLiveFile={onOpenLiveFile} /> : (
              <TurnView key={t.id} d={d} node={node} turn={t} first={node.kind === 'main' && i === 0 && !free} last={i === node.turns.length - 1}
                busy={busy} full={full} forking={forkAt === t.id} turnNo={turnNo} activeFileId={activeFileId} fileCache={fileCache}
                openings={openings} runningNodeIds={runningNodeIds} onOpenOpening={onOpenOpening}
                onOpen={onOpen} onRetry={onRetry} onOpenFile={onOpenFile}
                onFork={() => { carryDo({ type: 'fork', turn: t.id }); setMenu(true); }} />
            )
          ))}
          {pending && pending.retry == null ? <Asking paper={!!d.paperId} question={pending.question} run={pending.run} kind={node.kind} turnNo={turnNo} activeLiveFileKey={activeLiveFileKey} onOpenLiveFile={onOpenLiveFile} /> : null}
          {refused?.message ? <Refusal refused={refused} /> : null}
        </div>
        <TakeSelection scroller={scroller} label="引用" icon={<TextQuote />} onTake={(t) => field.current?.insert({ text: t.text, turn: t.turn, start: t.start, end: t.end })} />
      </div>
      <Composer field={field} busy={busy} stopping={stopping} blocked={blocked} ready={next.to !== 'none' && !tooLong} turnNo={turnNo}
        placeholder={carry.kind ? `问点什么，开一个新的${KINDS[carry.kind].label}…` : '接着问…（选中回复里的文字可以引用）'}
        menu={menu} onMenu={setMenu} full={full} kind={carry.kind} menuDisabled={!last}
        menuHead={`开一个新节点 · ${forkAt != null && forkAt !== last?.id ? `从第 ${turnNo(forkAt)} 轮岔出` : '从最后一轮岔出'}`}
        tags={carry.kind || carry.fork != null ? (
          <>
            {carry.kind ? <Tag className={`kind-${carry.kind}`} label={`去掉${KINDS[carry.kind].label}`} onX={() => carryDo({ type: 'unkind' })}><Dot kind={carry.kind} />{KINDS[carry.kind].label}</Tag> : null}
            {forkAt != null ? (
              <Tag className="fork" label="去掉岔出点" onX={carry.fork != null ? () => carryDo({ type: 'unfork' }) : undefined}><GitBranch />从第 {turnNo(forkAt)} 轮岔出</Tag>
            ) : null}
          </>
        ) : null}
        onKind={(k) => { carryDo({ type: 'kind', kind: k }); setMenu(false); field.current?.focus(); }} onChange={setAsked} onSend={submit} onStop={onStop}
        searchEnabled={searchEnabled} toggles={toggles} />
    </div>
  );
}

const NOTHING: Question = { text: '', attachments: [] };

// ForkHead says where a node forked and what it reads: the turn it forked
// from, then a line: everything above it is inherited, nothing after.
export function ForkHead({ d, node }: { d: ExplorationDetail; node: DialogueNode }) {
  const at = node.forkTurnId == null ? null : turnAt(d.nodes, node.forkTurnId);
  const seen = node.forkTurnId == null ? 0 : seenBy(d.nodes, node.forkTurnId).length;
  if (!at) return null;
  const from = at.node.kind === 'main' ? '主节点' : `「${at.node.name}」`;
  const turn = at.node.turns[at.index];
  return (
    <div className="dlg-forkhead">
      <div className="dlg-forkhead-title"><Dot kind={node.kind} /><b>{node.name}</b><span>{KINDS[node.kind].label} · 从{from}第 {at.index + 1} 轮岔出</span></div>
      <div className="dlg-forkhead-turn">
        <small>岔出的那一轮</small>
        <p>{plain(at.node.kind === 'main' && at.index === 0 && !isFreeExploration(d) ? (d.concept ? `${d.title}：${d.concept}` : d.explanation) : turn.reply)}</p>
      </div>
      <div className="dlg-rule"><span>继承到这一轮为止 · 共 {seen} 轮 · 之后的内容和其他节点不带进来</span></div>
    </div>
  );
}

// plain is the start of a reply as text, for a one-line excerpt.
const plain = (md: string) => md.replace(/<[^>]+>/g, ' ').replace(/[#*`>|_-]+/g, ' ').replace(/\s+/g, ' ').trim().slice(0, 120);

// FirstTurnReply renders the exploration's first turn (structured analysis
// or free-form inquiry answer).
export function FirstTurnReply({ d }: { d: ExplorationDetail }) {
  if (!d.concept) {
    return (
      <div className="dlg-reply prose-wrap">
        <LazyMarkdown math text={d.explanation} components={documentParts} />
      </div>
    );
  }
  return (
    <div className="dlg-reply dlg-analysis">
      <h3 className="analysis-title"><MathText text={d.title} /></h3>
      <p className="analysis-concept"><MathText text={d.concept} /></p>
      <div className="analysis-label">概念解释</div>
      <div className="analysis-explanation"><LazyMarkdown math text={d.explanation} components={documentParts} /></div>
    </div>
  );
}

// ForkChips renders chips for saved child nodes forked from a turn, plus any
// in-progress branches currently opening from that turn.
export function ForkChips({ forks, openingsHere, runningNodeIds, onOpen, onOpenOpening }: {
  forks: DialogueNode[]; openingsHere: Array<{ key: string; opening: Opening }>; runningNodeIds?: Set<number>; onOpen: (id: number) => void; onOpenOpening: (key: string) => void;
}) {
  if (!forks.length && !openingsHere.length) return null;
  return (
    <div className="exp-page-forks">
      {forks.map((n) => {
        const running = runningNodeIds?.has(n.id);
        return (
          <button type="button" key={n.id} className={cn('dlg-chip', `kind-${n.kind}`)} onClick={() => onOpen(n.id)} title={`${KINDS[n.kind].label}：${n.name}${running ? '（生成中）' : ''}`}>
            <Dot kind={n.kind} /><span>{n.name}</span><small>{running ? '生成中…' : `${n.turns.length} 轮`}</small>
          </button>
        );
      })}
      {openingsHere.map(({ key, opening }) => (
        <button type="button" key={key} className={cn('dlg-chip', `kind-${opening.kind}`)} onClick={() => onOpenOpening(key)} title={`${openingName(opening.kind)}（生成中）`}>
          <Dot kind={opening.kind} /><span>{openingName(opening.kind)}</span><small>生成中…</small>
        </button>
      ))}
    </div>
  );
}

// TurnView is a question and its reply. The main node's first turn is the
// question the analysis stands for (the server's, ADR 0011) and the
// analysis in full, as the analysis popover shows it. Under the reply:
// copy, the icon to fork a node from the turn (greyed out once the
// dialogue is full), try again when it failed, and a chip for each node
// opened on it. forking: the turn is marked as where a new node forks from.
function TurnView({ d, node, turn: t, first, last, busy, full, forking, turnNo, activeFileId, fileCache, openings, runningNodeIds, onOpenOpening, onOpen, onFork, onRetry, onOpenFile }: {
  d: ExplorationDetail; node: DialogueNode; turn: Turn; first: boolean; last: boolean; busy: boolean; full: boolean; forking: boolean;
  turnNo: TurnNo; activeFileId: number | null; fileCache: MutableRefObject<Map<number, ExplorationFile>>;
  openings: Array<{ key: string; opening: Opening }>; runningNodeIds: Set<number>; onOpenOpening: (key: string) => void;
  onOpen: (id: number) => void; onFork: () => void; onRetry: (t: Turn) => void; onOpenFile: (f: TurnFile) => void;
}) {
  const forks = forksAt(d.nodes, t.id);
  const openingsHere = openings.filter((o) => o.opening.fork === t.id);
  // what the reply may cite: the sources of its chain (ADR 0013)
  const table = useMemo(() => citationTable(d.nodes, t.id), [d.nodes, t.id]);
  const stop = t.meta.interrupted ? INTERRUPTED[t.meta.interrupted] : null;
  const retriable = !!t.meta.interrupted && last && !forks.length && !first;
  return (
    <div className={cn('dlg-turn exp-page-turn', forking && 'forking')} data-turn={t.id}>
      <Asked question={first ? { text: d.firstQuestion, attachments: [] } : t.question} kind={node.kind} turnNo={turnNo} />
      {forking ? <div className="exp-page-here"><GitBranch aria-hidden />从此处岔出</div> : null}
      {first ? (
        <FirstTurnReply d={d} />
      ) : (
        <>
          {t.reply ? (
            <div className="dlg-reply prose-wrap">
              <CitedMarkdown text={t.reply} table={table} components={documentParts} />
            </div>
          ) : null}
          <TurnFiles expId={d.id} files={t.files} activeFileId={activeFileId} onOpenFile={onOpenFile} cache={fileCache} />
          <AnswerLinks d={d} turn={t} />
          {stop ? (
            <div className={cn('dlg-stop', t.meta.interrupted === 'failed' && 'failed')} role="status">
              <div><b>{stop.title}</b><span>{stop.body}</span></div>
              {retriable && t.meta.interrupted !== 'credits_exhausted' ? <button type="button" disabled={busy} onClick={() => onRetry(t)}><RotateCcw />重试</button> : null}
            </div>
          ) : null}
        </>
      )}
      {first || t.reply ? (
        <div className="exp-page-acts dlg-turn-acts">
          {first ? null : <button type="button" aria-label="复制" title="复制" onClick={() => { void navigator.clipboard?.writeText(t.reply); toast.success('已复制'); }}><Copy /></button>}
          <button type="button" className={cn(forking && 'on')} aria-label="从这一轮岔出" title={full ? FULL_TEXT : '从这一轮岔出'} disabled={full || busy} onClick={onFork}><GitBranch /></button>
        </div>
      ) : null}
      <ForkChips forks={forks} openingsHere={openingsHere} runningNodeIds={runningNodeIds} onOpen={onOpen} onOpenOpening={onOpenOpening} />
    </div>
  );
}

// Asked is a question as asked: the selections it carried unquoted above
// it, the passages it quoted as tags among its words; formulas drawn (a
// paper's selection holds its formulas as $TeX$).
function Asked({ question: q, kind, turnNo }: { question: Question; kind: NodeKind; turnNo: TurnNo }) {
  const { above } = readQuestion(q);
  return (
    <div className="dlg-asked">
      <div className="dlg-asked-bubble">
        {above.map((a, i) => <div key={i} className={cn('dlg-fragment', `kind-${kind}`)}><small>选中片段</small>「<MathText text={a.text} />」</div>)}
        {q.text ? <span><QuotedWords question={q} turnNo={turnNo} /></span> : null}
      </div>
    </div>
  );
}

const NO_SOURCES = new Map<number, Cited>();
const EMPTY_LIVE_FILES: LiveFile[] = [];

// Asking is a turn being answered: the question, the lookups (a list
// while nothing is written, one line after), live file cards, and the reply as
// it streams. asked, when given, shows the question in place of the usual
// bubble. On a paper (paper), the answer is linked to the paper's other
// sections.
export function Asking({
  question,
  run,
  kind,
  asked,
  paper,
  turnNo = () => null,
  activeLiveFileKey,
  onOpenLiveFile,
}: {
  question: Question;
  run: Run;
  kind: NodeKind;
  asked?: ReactNode;
  paper?: boolean;
  turnNo?: TurnNo;
  activeLiveFileKey?: string | null;
  onOpenLiveFile?: (f: LiveFile) => void;
}) {
  return (
    <div className="dlg-turn asking" aria-live="polite" aria-busy="true">
      {asked ?? <Asked question={question} kind={kind} turnNo={turnNo} />}
      {run.text ? <Lookups activities={run.activities} /> : run.activities.length ? <Ticker activities={run.activities} /> : null}
      {run.thinking && !run.text ? <p className="analysis-wait thinking"><span className="analysis-dot" aria-hidden />正在思考…</p> : null}
      {!run.text && !run.thinking && !run.activities.length && !run.files.length ? <p className="analysis-wait">正在回答…</p> : null}
      {/* its sources are known once it is kept: until then a citation shows nothing */}
      {run.text ? <div className={cn('dlg-reply analysis-explanation', !run.linking && 'caret')}><CitedMarkdown text={run.text} table={NO_SOURCES} /></div> : null}
      <LiveFiles files={run.files} activeKey={activeLiveFileKey} onOpenFile={onOpenLiveFile} />
      {run.linking ? <p className="analysis-wait thinking dlg-linking"><span className="analysis-dot" aria-hidden />{paper ? '正在关联本文其他节…' : '正在关联课程内容…'}</p> : null}
    </div>
  );
}

// AnswerLinks is the end of a reply that links it (ADR 0011): to the
// course, or on a paper to its other sections (#253); a line for each
// place, with how it relates; nothing when the turn linked none.
export function AnswerLinks({ d, turn: t }: { d: ExplorationDetail; turn: Turn }) {
  const paper = !!d.paperId;
  const items = paper ? paperLinkItems(d.paperId!, t.paperLinks) : courseLinkItems(d.courseId, t.courseLinks);
  if (!items.length) return null;
  const title = paper ? '本文里的相关内容' : '课程里的相关内容';
  // on the paper's own reader, a link goes to its section without leaving
  const here = paper && location.pathname === `/papers/${d.paperId}/read`;
  const go = (e: MouseEvent<HTMLAnchorElement>, href: string) => {
    if (!here) return;
    e.preventDefault();
    goToSection(decodeURIComponent(href.slice(href.indexOf('#') + 1)));
  };
  return (
    <aside className="dlg-links" aria-label={title}>
      <div className="dlg-links-title"><BookOpen aria-hidden />{title}</div>
      <ul>
        {items.map((l) => (
          <li key={l.href}>
            <Link href={l.href} className="dlg-links-place" onClick={(e) => go(e, l.href)}>{l.place}</Link>
            {l.note ? <span>{l.note}</span> : null}
          </li>
        ))}
      </ul>
    </aside>
  );
}

export function Refusal({ refused }: { refused: Refused }) {
  const title = refused.code === 'context_too_long' ? '对话太长，模型容纳不下'
    : refused.code === 'credits_insufficient' ? '积分不足'
    : refused.code === 'too_many_runs' ? '后台任务已达上限'
    : refused.code === 'node_run_in_progress' || refused.code === 'exploration_run_in_progress' ? '这个节点正在生成中'
    : '没能发出这一轮';
  return <div className="dlg-stop" role="alert"><div><b>{title}</b><span>{refused.message}</span></div></div>;
}

// Taken is a passage selected in a reply: its text, its turn, the range on
// the page, and where it sits in the reply's text.
export type Taken = { turn: number; text: string; range: Range; start: number; end: number };

// TakeSelection offers a button (label) under a selection made in a reply
// of the node, once the selection is finished (see SelectionBar), to take
// it into the next question: carried with it on a narrow screen, quoted in
// its words on a wide one.
export function TakeSelection({ scroller, label, icon, onTake }: {
  scroller: RefObject<HTMLDivElement | null>; label: string; icon: ReactNode; onTake: (t: Taken) => void;
}) {
  const read = (at: Range): Taken | null => {
    const box = scroller.current;
    const raw = at.toString();
    const text = raw.trim().slice(0, 2000);
    const reply = (at.commonAncestorContainer instanceof Element ? at.commonAncestorContainer : at.commonAncestorContainer.parentElement)?.closest('.dlg-reply');
    const turn = reply?.closest<HTMLElement>('[data-turn]');
    if (!box || !text || !reply || !turn || !box.contains(turn)) return null;
    // where it starts in the reply's text
    const before = document.createRange();
    before.selectNodeContents(reply);
    before.setEnd(at.startContainer, at.startOffset);
    const start = before.toString().length + raw.length - raw.trimStart().length;
    return { turn: Number(turn.dataset.turn), text, range: at.cloneRange(), start, end: start + text.length };
  };
  return (
    <SelectionBar read={read} label={label} scroller={scroller}>
      {(t, done) => <button type="button" className="ann-btn" onClick={() => { done(); onTake(t); }}>{icon}{label}</button>}
    </SelectionBar>
  );
}

// Tag is a tag in the box, with ✕ to take it off unless onX is absent
// (a tag that follows from the others)
export function Tag({ className, label, onX, children }: { className: string; label: string; onX?: () => void; children: ReactNode }) {
  return <span className={cn('exp-page-tag', className, !onX && 'fixed')}>{children}{onX ? <button type="button" aria-label={label} onClick={onX}><X /></button> : null}</span>;
}

// KindMenu offers the kinds of node to open with the next question, over
// the box; head says where it forks from, kind is the one picked.
export function KindMenu({ head, full, kind, onKind }: { head: string; full: boolean; kind: NewKind | null; onKind: (k: NewKind) => void }) {
  return (
    <div className="exp-page-menu" role="menu" aria-label="节点类型">
      <div className="exp-page-menu-head">{head}</div>
      {NEW_KINDS.map((k) => (
        <button type="button" key={k} role="menuitem" disabled={full} className={cn(kind === k && 'on')} onClick={() => onKind(k)}>
          <Dot kind={k} /><span><b>{KINDS[k].label}</b><small>{KINDS[k].hint}</small></span>
        </button>
      ))}
      {full ? <div className="exp-page-menu-full">{FULL_TEXT}</div> : null}
    </div>
  );
}

// Composer is the box to ask the next question, a card over the foot of
// the drawer, with the credit line under it: the tags of what it carries
// (the kind of node, the turn marked) on a line of their own at its top,
// the field with the quotes among the words, and under them ＋ for the
// kinds of node (menu), why it cannot be sent (blocked), and send.
function Composer({ field, busy, stopping, blocked, ready, placeholder, turnNo, menu, onMenu, menuHead, full, kind, menuDisabled, onKind, tags, onChange, onSend, onStop, searchEnabled, toggles }: {
  field: RefObject<FieldHandle | null>; busy: boolean; stopping: boolean; blocked: string; ready: boolean; placeholder: string; turnNo: TurnNo;
  menu: boolean; onMenu: (on: boolean) => void; menuHead: string; full: boolean; kind: NewKind | null; menuDisabled?: boolean;
  onKind: (k: NewKind) => void; tags: ReactNode; onChange: (q: Question) => void; onSend: () => void; onStop: () => void; searchEnabled?: boolean; toggles?: ReactNode;
}) {
  const box = useRef<HTMLDivElement>(null);
  // the kinds go on a press anywhere else
  useEffect(() => {
    if (!menu) return undefined;
    const away = (e: Event) => { if (!box.current?.contains(e.target as Node)) onMenu(false); };
    document.addEventListener('pointerdown', away);
    return () => document.removeEventListener('pointerdown', away);
  }, [menu, onMenu]);
  return (
    <div className="dlg-composer">
      <div className={cn('dlg-box dlg-card', busy && 'off')} ref={box}>
        {menu ? <KindMenu head={menuHead} full={full} kind={kind} onKind={onKind} /> : null}
        {tags ? <div className="dlg-card-tags">{tags}</div> : null}
        <QuoteField handle={field} placeholder={placeholder} label="接着问" turnNo={turnNo} onChange={onChange} onEnter={() => { if (ready && !busy) onSend(); }} />
        <div className="dlg-card-foot">
          <button type="button" className={cn('exp-page-plus', menu && 'on')} aria-label="开节点" title="开一个新节点" aria-expanded={menu} disabled={menuDisabled} onClick={() => onMenu(!menu)}><Plus /></button>
          <span className="dlg-card-note">{blocked}</span>
          {toggles}
          <button type="button" className={cn('dlg-send', busy && 'stop')} aria-label={busy ? '停止生成' : '发送'} title={busy ? '停止生成' : '发送'} disabled={busy ? stopping : !ready} onClick={busy ? onStop : onSend}>
            {busy ? <Square /> : <ArrowUp />}
          </button>
        </div>
      </div>
      <CreditLine searchEnabled={searchEnabled} />
    </div>
  );
}

// CreditLine names the service that writes the replies; it opens what is
// sent to it. It stays at the foot of every drawer.
export function CreditLine({ searchEnabled = true }: { searchEnabled?: boolean } = {}) {
  const [notice, setNotice] = useState(false);
  const user = useUser();
  return (
    <div className="dlg-composer dlg-credit">
      <Credit provider={user?.aiProvider} own={user?.ownModels} open={notice} onToggle={() => setNotice((v) => !v)} />
      {notice ? <Notice search={searchEnabled ? user?.aiSearch : undefined} className="dlg-notice" /> : null}
    </div>
  );
}

// NodeMap is the whole tree drawn top down, read only: where the reader
// is (a halo) and the path there; numbers on the lines say which turn a
// node forked from. It folds away with its fixed ≡ button.
function NodeMap({ nodes, current }: { nodes: DialogueNode[]; current: number }) {
  const [open, setOpen] = useState(true);
  const W = 260;
  const m = useMemo(() => mapLayout(nodes, { col: 60, row: 62, top: 46, left: 30 }), [nodes]);
  const shift = Math.max(0, (W - m.width - 6) / 2);
  const onPath = new Set(pathTo(nodes, current).map((n) => n.id));
  const spots = [...m.at.values()];
  return (
    <aside className={cn('dlg-map', open && 'open')} aria-label="节点图">
      <button type="button" className="dlg-map-toggle" title={open ? '收起节点图' : '展开节点图'} aria-expanded={open} onClick={() => setOpen((v) => !v)}><Menu /></button>
      {!open ? <div className="dlg-map-folded">节点图</div> : null}
      <div className="dlg-map-inner">
        <div className="dlg-map-title">节点图 · {nodes.length - 1} 个节点</div>
        <div className="dlg-map-scroll">
          <svg width={Math.max(W, m.width)} height={m.height + 20} role="img" aria-label="节点图">
            {spots.filter((s) => s.node.parentId != null).map((s) => {
              const p = m.at.get(s.node.parentId!)!;
              const hot = onPath.has(s.node.id);
              const my = (p.y + s.y) / 2;
              return (
                <g key={s.node.id} className={cn('dlg-map-edge', `kind-${s.node.kind}`, hot && 'hot')}>
                  <path d={`M${p.x + shift},${p.y + 6} C${p.x + shift},${my} ${s.x + shift},${my} ${s.x + shift},${s.y - 6}`} />
                  <text x={s.x + shift + 5} y={s.y - 12}>{s.fork}</text>
                </g>
              );
            })}
            {spots.map((s) => {
              const cur = s.node.id === current;
              const name = s.node.kind === 'main' ? '主节点' : s.node.name.length > 5 ? `${s.node.name.slice(0, 4)}…` : s.node.name;
              return (
                <g key={s.node.id} className={cn('dlg-map-node', `kind-${s.node.kind}`, onPath.has(s.node.id) && 'hot', cur && 'current')}>
                  <title>{s.node.name}</title>
                  {cur ? <circle className="halo" cx={s.x + shift} cy={s.y} r={10} /> : null}
                  <circle className="dot" cx={s.x + shift} cy={s.y} r={cur ? 4.5 : 4} />
                  <text x={s.x + shift} y={s.node.parentId == null ? s.y - 18 : s.y + 24}>{name}</text>
                </g>
              );
            })}
          </svg>
        </div>
      </div>
    </aside>
  );
}
