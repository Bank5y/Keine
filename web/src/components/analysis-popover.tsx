import { useCallback, useEffect, useReducer, useRef, useState, type ComponentProps, type MutableRefObject, type ReactNode } from 'react';
import { createPortal } from 'react-dom';
import { Brain, ChevronDown, ChevronUp, Globe, Info, MessageCircleQuestionMark, Pin, RotateCcw, Sparkles, X } from 'lucide-react';
import { toast } from 'sonner';
import type { Components, ExtraProps } from 'react-markdown';
import { CodeBlock } from '@/components/code-block';
import { MathText } from '@/components/math-text';
import { LazyMarkdown } from '@/components/lazy-markdown';
import { Mermaid } from '@/components/mermaid';
import { Button } from '@/components/ui/button';
import { Dialog } from '@/components/ui/dialog';
import { analyze, hasContent, initial, MAX_QUESTION, pinRefusals, step, type AnalysisState, type LessonLength, type Length, type Part, type Parts, type Refusal } from '@/lib/analysis';
import { ApiError } from '@/lib/api';
import { useContainScroll } from '@/lib/contain-scroll';
import { pinAnalysis, placePath, type Exploration, type Place } from '@/lib/explorations';
import type { Quote } from '@/lib/annotations';
import { readNotice, useUser } from '@/lib/session';
import { resolveAskToggles, type RunToggleOverrides } from '@/lib/run-toggles';
import { currentLine, progressLines, statusLine, summary, webDown, type ProgressLine, type ToolActivity } from '@/lib/progress';
import { creditLine, type OwnModelsState } from '@/lib/own-model';
import { cn } from '@/lib/utils';

const WIDTH = 440;

// where the popover opens: under the selection, level with its left edge
// (left in the viewport, bottom in the document)
export interface Anchor { left: number; bottom: number }

// a node of the rendered Markdown, as far as its text goes
type TextNode = { type: string; value?: string; children?: TextNode[] };

// textOf is the text of a node, as written.
const textOf = (n: TextNode | undefined): string =>
  !n ? '' : n.type === 'text' ? n.value ?? '' : (n.children ?? []).map(textOf).join('');

// a ```mermaid block draws once the answer is complete; while it streams,
// and if it cannot be drawn, it stays a code block
function diagrams(draw: boolean): Components {
  return {
    pre: (props: ComponentProps<'pre'> & ExtraProps) => {
      const code = props.node?.children.find((c) => c.type === 'element' && c.tagName === 'code');
      const cls = code && code.type === 'element' ? code.properties.className : undefined;
      const isMermaid = Array.isArray(cls) && cls.includes('language-mermaid');
      if (!isMermaid || !draw) return <CodeBlock {...props} />;
      return <Mermaid code={textOf(code as TextNode).replace(/\n$/, '')} fallback={<CodeBlock {...props} />} />;
    },
  };
}
const streamingParts = diagrams(false);
const finishedParts = diagrams(true);
// documentParts renders a finished document's Markdown, diagrams drawn
export const documentParts = finishedParts;

// Pinning is where pinning a finished analysis stands: refused, the
// content stays and the popover says why.
type Pinning = { status: 'idle' } | { status: 'pinning' } | ({ status: 'refused'; message: string } & Refusal);

// AnalysisPopover asks the assistant to analyze a selection (or answer a
// reader's custom question when mode === 'ask') and shows the answer as it
// streams: loading, streaming, done, or an error to retry.
// A finished answer can be pinned (固定探索), which hands the exploration
// to onPinned. Closing it (Esc, a press outside, ×) asks first once it
// shows some of an answer, since an analysis/inquiry not pinned is thrown away.
// docked, it stands in the box it is given (a narrow screen's sheet)
// rather than under its text, and leaves presses outside it to that box,
// which closes it through close (asking first in the same way).
export function AnalysisPopover({ place, quote, at, mode = 'analyze', onClose, onPinned, docked }: {
  place: Place; quote: Quote; at: Anchor | null; mode?: 'analyze' | 'ask'; onClose: () => void; onPinned: (e: Exploration) => void;
  docked?: { close: MutableRefObject<() => void> };
}) {
  const isAsk = mode === 'ask';
  const user = useUser();
  const [state, dispatch] = useReducer(step, initial);
  const [attempt, setAttempt] = useState(0);
  const [asking, setAsking] = useState(false);
  const [draft, setDraft] = useState('');
  const [submittedQuestion, setSubmittedQuestion] = useState<string | null>(null);
  const [askOverride, setAskOverride] = useState<RunToggleOverrides>({});
  const [submittedToggles, setSubmittedToggles] = useState<{ webSearch: boolean; thinking: boolean } | null>(null);
  // a reader who has not read the notice reads it first, and starts the
  // run with 分析 (#132); in ask mode, the run starts once the question is sent
  const [started, setStarted] = useState(() => !isAsk && !!user?.aiNoticeRead);
  const [noticeOpen, setNoticeOpen] = useState(false);
  // how much of a long lesson to send, once the reader chose (#131)
  const [length, setLength] = useState<Length>();
  const [choice, setChoice] = useState<Length>('related');
  const box = useRef<HTMLDivElement>(null);
  const [pinning, setPinning] = useState<Pinning>({ status: 'idle' });
  // a scroll over the popover stays in it, never moving the page (#181)
  useContainScroll(box);

  const askToggles = resolveAskToggles(user?.analysisSettings, askOverride, user?.aiCapabilities?.analysis);
  const analyzeWillSearch = askToggles.canWeb && (user?.analysisSettings?.webSearch ?? true);

  useEffect(() => {
    if (!started || (isAsk && submittedQuestion === null)) return undefined;
    const ctl = new AbortController();
    void analyze(
      place,
      quote,
      length,
      dispatch,
      ctl.signal,
      submittedQuestion ?? undefined,
      isAsk && submittedToggles ? submittedToggles : undefined,
    );
    return () => ctl.abort();
  }, [placePath(place), quote, attempt, started, length, isAsk, submittedQuestion, submittedToggles]); // eslint-disable-line react-hooks/exhaustive-deps

  const start = () => {
    setStarted(true);
    // the run goes ahead whether or not the mark is saved; unsaved, the
    // notice shows again next time
    readNotice().catch(() => {});
  };

  const submitAsk = () => {
    const q = draft.trim();
    if (!q || q.length > MAX_QUESTION) return;
    setSubmittedToggles({ webSearch: askToggles.webSearch, thinking: askToggles.thinking });
    setSubmittedQuestion(q);
    setStarted(true);
    if (!user?.aiNoticeRead) readNotice().catch(() => {});
  };

  const stateRef = useRef<AnalysisState>(state);
  stateRef.current = state;
  const requestClose = useCallback(() => {
    if (hasContent(stateRef.current)) setAsking(true);
    else onClose();
  }, [onClose]);
  if (docked) docked.close.current = requestClose;

  useEffect(() => {
    if (asking) return undefined;
    // a lightbox over the popover (a diagram's) takes its own presses and Esc
    const onDown = (e: PointerEvent) => {
      if (docked) return;
      if (box.current?.contains(e.target as Node) || (e.target as Element).closest?.('[data-lightbox]')) return;
      requestClose();
    };
    const onKey = (e: KeyboardEvent) => { if (e.key === 'Escape' && !e.defaultPrevented) requestClose(); };
    document.addEventListener('pointerdown', onDown);
    document.addEventListener('keydown', onKey);
    return () => { document.removeEventListener('pointerdown', onDown); document.removeEventListener('keydown', onKey); };
  }, [asking, requestClose, docked]);

  const retry = () => { dispatch({ type: 'start' }); setPinning({ status: 'idle' }); setAttempt((n) => n + 1); };

  const pin = (analysisId: string) => {
    setPinning({ status: 'pinning' });
    pinAnalysis(place, analysisId).then(onPinned).catch((ex: unknown) => {
      const refusal = ex instanceof ApiError ? pinRefusals[ex.code] : undefined;
      if (refusal) { setPinning({ status: 'refused', ...refusal, message: (ex as ApiError).message }); return; }
      toast.error(ex instanceof ApiError ? ex.message : '没能固定，请重试。');
      setPinning({ status: 'idle' });
    });
  };
  const left = at ? Math.max(16, Math.min(at.left - 3, innerWidth - WIDTH - 16) + scrollX) : 0;

  const credit = <Credit provider={user?.aiProvider} own={user?.ownModels} open={noticeOpen} onToggle={() => setNoticeOpen((v) => !v)} />;
  let main: ReactNode, foot: ReactNode;
  if (isAsk && submittedQuestion === null) {
    main = (
      <div className="analysis-body">
        <textarea
          className="analysis-ask-input"
          autoFocus
          rows={3}
          maxLength={MAX_QUESTION}
          placeholder="针对这段内容，你想问什么？"
          aria-label="问询问题"
          value={draft}
          onChange={(e) => setDraft(e.target.value)}
          onKeyDown={(e) => {
            if (e.key === 'Enter' && (!e.shiftKey || e.metaKey || e.ctrlKey) && !e.nativeEvent.isComposing) {
              e.preventDefault();
              submitAsk();
            }
          }}
        />
        <div className="ask-toggle-bar">
          <div className="ask-toggle-row">
            <div className="ask-toggle-pills">
              <button
                type="button"
                className={cn(
                  'ask-toggle-pill',
                  askToggles.webSearch && 'on',
                  !askToggles.canWeb && 'is-disabled',
                  askToggles.webOverridden && 'is-overridden',
                )}
                aria-pressed={askToggles.webSearch}
                aria-disabled={!askToggles.canWeb}
                title={
                  !askToggles.canWeb
                    ? askToggles.webReason
                    : askToggles.webOverridden
                      ? '已单次临时调整，本次问询生效'
                      : '切换本次问询是否联网搜索'
                }
                onClick={() => {
                  if (!askToggles.canWeb) { toast.info(askToggles.webReason); return; }
                  setAskOverride((o) => ({ ...o, webSearch: !askToggles.webSearch }));
                }}
              >
                <Globe size={13} />
                <span>联网</span>
                {askToggles.webOverridden ? <span className="ask-toggle-dot" aria-label="本次临时修改" /> : null}
              </button>

              <button
                type="button"
                className={cn(
                  'ask-toggle-pill',
                  askToggles.thinking && 'on',
                  !askToggles.canThink && 'is-disabled',
                  askToggles.thinkOverridden && 'is-overridden',
                )}
                aria-pressed={askToggles.thinking}
                aria-disabled={!askToggles.canThink}
                title={
                  !askToggles.canThink
                    ? askToggles.thinkReason
                    : askToggles.thinkOverridden
                      ? '已单次临时调整，本次问询生效'
                      : '切换本次问询是否开启思考'
                }
                onClick={() => {
                  if (!askToggles.canThink) { toast.info(askToggles.thinkReason); return; }
                  setAskOverride((o) => ({ ...o, thinking: !askToggles.thinking }));
                }}
              >
                <Brain size={13} />
                <span>思考</span>
                {askToggles.thinkOverridden ? <span className="ask-toggle-dot" aria-label="本次临时修改" /> : null}
              </button>
            </div>

            <div className="ask-toggle-meta">
              {askToggles.webOverridden || askToggles.thinkOverridden ? (
                <button type="button" className="ask-toggle-reset" onClick={() => setAskOverride({})}>
                  <RotateCcw size={11} />
                  恢复默认
                </button>
              ) : (
                <span className="ask-toggle-hint">跟随个人设置</span>
              )}
            </div>
          </div>

          {(!askToggles.canWeb || !askToggles.canThink) ? (
            <div className="ask-toggle-note" role="status">
              <Info size={12} />
              <span>{[!askToggles.canWeb ? askToggles.webReason : '', !askToggles.canThink ? askToggles.thinkReason : ''].filter(Boolean).join('；')}</span>
            </div>
          ) : null}
        </div>
        {!user?.aiNoticeRead ? (
          <>
            <p className="analysis-lead" style={{ marginTop: 10 }}>问询会把下面这些内容发给 {user?.aiProvider || '模型服务'}，由它生成回答。</p>
            <Notice search={askToggles.webSearch ? user?.aiSearch : undefined} className="analysis-notice" paper={'paperId' in place} />
          </>
        ) : null}
      </div>
    );
    foot = (
      <div className="analysis-foot">
        {user?.aiNoticeRead ? credit : <span>{creditLine(user?.aiProvider, user?.ownModels)}</span>}
        <Button size="sm" variant="default" disabled={!draft.trim() || draft.trim().length > MAX_QUESTION} onClick={submitAsk}><MessageCircleQuestionMark />提问</Button>
      </div>
    );
  } else if (!started) {
    main = (
      <div className="analysis-body">
        <p className="analysis-lead">分析会把下面这些内容发给 {user?.aiProvider || '模型服务'}，由它生成解读。</p>
        <Notice search={analyzeWillSearch ? user?.aiSearch : undefined} className="analysis-notice" paper={'paperId' in place} />
      </div>
    );
    foot = (
      <div className="analysis-foot">
        <span>{creditLine(user?.aiProvider, user?.ownModels)}</span>
        <Button size="sm" variant="default" onClick={start}><Sparkles />分析</Button>
      </div>
    );
  } else if (state.status === 'choose') {
    main = <Choose length={state.length} choice={choice} onChange={setChoice} />;
    foot = (
      <div className="analysis-foot">
        {credit}
        <Button size="sm" variant="default" onClick={() => { dispatch({ type: 'start' }); setLength(choice); setAttempt((n) => n + 1); }}>
          {isAsk ? <><MessageCircleQuestionMark />提问</> : <><Sparkles />分析</>}
        </Button>
      </div>
    );
  } else {
    main = <Body state={state} isAsk={isAsk} paper={'paperId' in place} question={submittedQuestion} />;
    foot = <Foot state={state} isAsk={isAsk} pinning={pinning} onRetry={retry} onPin={pin}>{credit}</Foot>;
  }

  const panel = (
        <div ref={box} className={cn('analysis', docked && 'docked')} role={docked ? 'region' : 'dialog'} aria-label={isAsk ? '问询' : '分析'} style={docked || !at ? undefined : { left, top: at.bottom + 12 }}>
          <div className="analysis-head">
            {isAsk ? <MessageCircleQuestionMark className="analysis-mark" /> : <Sparkles className="analysis-mark" />}
            <span className="analysis-kind">{isAsk ? '问询' : '分析'}</span>
            <span className="analysis-quote" title={quote.translated ?? quote.quote}>「<MathText text={quote.translated ?? quote.quote} />」</span>
            <button type="button" className="analysis-close" aria-label="关闭" onClick={requestClose}><X /></button>
          </div>
          {main}
          {noticeOpen ? (
            <div className="analysis-notice-panel" id="analysis-notice">
              <div className="analysis-notice-title">发给第三方服务的内容</div>
              <Notice
                search={isAsk ? ((submittedToggles?.webSearch ?? askToggles.webSearch) ? user?.aiSearch : undefined) : (analyzeWillSearch ? user?.aiSearch : undefined)}
                paper={'paperId' in place}
              />
            </div>
          ) : null}
          {foot}
        </div>
  );
  return (
    <>
      {docked ? panel : createPortal(panel, document.body)}
      <Dialog open={asking} onOpenChange={(v) => { if (!v) setAsking(false); }} title={isAsk ? '丢弃这次问询？' : '丢弃这次分析？'}>
        <p>{isAsk ? '问询结果尚未固定，关闭后将丢弃。' : '分析结果尚未固定，关闭后将丢弃。'}</p>
        <div className="head-actions">
          <Button onClick={() => setAsking(false)}>继续查看</Button>
          <Button variant="default" onClick={() => { setAsking(false); onClose(); }}>丢弃</Button>
        </div>
      </Dialog>
    </>
  );
}

// the section text is being written into, which shows the caret
function writing(state: AnalysisState): Part | null {
  if (state.status !== 'streaming' || state.awaitingText) return null;
  const p = state.parts;
  return p.explanation ? 'explanation' : p.concept ? 'concept' : 'title';
}

// Line is a line of the progress: a running one has a pulsing dot, a
// failed one says why, unless what is said beside it already says so.
function Line({ l, beside }: { l: ProgressLine; beside?: string }) {
  const note = l.failed && l.note !== beside ? <span className="analysis-failed">{l.note ?? '失败'}</span> : null;
  return <><span className="analysis-dot" aria-hidden /><span className="analysis-line-text">{l.text}</span>{note}</>;
}

// Progress lists every lookup of the run.
export function Progress({ activities }: { activities: ToolActivity[] }) {
  return (
    <ul className="analysis-progress">
      {progressLines(activities).map((l, i) => <li key={i} className={cn(l.running && 'running', l.failed && 'failed')}><Line l={l} /></li>)}
    </ul>
  );
}

const SLIDE_MS = 200;
// how long a failed call shows before the line goes back to the others
const FLASH_MS = 1500;

const keyOf = (l: ProgressLine | null) => (l ? `${l.text}|${l.running}|${l.failed}` : '');

// Ticker is the progress while the run looks things up (#182): one line,
// the latest call, the old line sliding up and out as the next slides in.
// A failed call flashes, then the line goes back to what still runs. That
// web search is out stays beside it. A screen reader is not told of every
// change.
export function Ticker({
  activities,
  thinking = false,
  hasLiveFiles = false,
  fallback,
}: {
  activities: ToolActivity[];
  thinking?: boolean;
  hasLiveFiles?: boolean;
  fallback?: string;
}) {
  // the failure on show, by the change that made it, settles after a moment
  const latest = activities.reduce((n, a) => Math.max(n, a.seq ?? 0), 0);
  const failing = currentLine(activities)?.failed ? latest : 0;
  const [settled, setSettled] = useState(0);
  useEffect(() => {
    if (!failing) return undefined;
    const t = window.setTimeout(() => setSettled(failing), FLASH_MS);
    return () => window.clearTimeout(t);
  }, [failing]);
  const isSettled = failing !== 0 && settled === failing;
  const line = (thinking || hasLiveFiles || fallback !== undefined)
    ? statusLine(activities, { thinking, hasLiveFiles, fallback, settled: isSettled })
    : currentLine(activities, isSettled);
  const down = webDown(activities);
  const key = keyOf(line);

  // the line before slides out while this one slides in
  const before = useRef<ProgressLine | null>(line);
  const [leaving, setLeaving] = useState<ProgressLine | null>(null);
  useEffect(() => {
    const was = before.current;
    before.current = line;
    if (!was || keyOf(was) === key || matchMedia('(prefers-reduced-motion: reduce)').matches) { setLeaving(null); return undefined; }
    setLeaving(was);
    const t = window.setTimeout(() => setLeaving(null), SLIDE_MS);
    return () => window.clearTimeout(t);
  }, [key]); // eslint-disable-line react-hooks/exhaustive-deps -- line changes with key

  if (!line) return null;
  const cls = (l: ProgressLine) => cn('analysis-tick', l.running && 'running', l.failed && 'failed');
  return (
    <div className="analysis-ticker" aria-live="off">
      <div className="analysis-ticker-roll">
        {leaving ? <div key={`out-${keyOf(leaving)}`} className={cn(cls(leaving), 'leaving')} aria-hidden><Line l={leaving} beside={down} /></div> : null}
        <div key={key} className={cn(cls(line), leaving && 'entering')}><Line l={line} beside={down} /></div>
      </div>
      {down ? <span className="analysis-web-down">{down}</span> : null}
    </div>
  );
}

// Lookups fold into one line once the answer shows; it opens to the list,
// with why each failed call failed. That web search is out stays on it.
export function Lookups({ activities }: { activities: ToolActivity[] }) {
  const [open, setOpen] = useState(false);
  const line = summary(activities);
  const down = webDown(activities);
  if (!line) return null;
  return (
    <div className="analysis-lookups">
      <button type="button" className={cn('analysis-lookups-toggle', open && 'open')} aria-expanded={open} onClick={() => setOpen((v) => !v)}>
        {line}<ChevronDown />
      </button>
      {down ? <span className="analysis-web-down">{down}</span> : null}
      {open ? <Progress activities={activities} /> : null}
    </div>
  );
}

function Body({ state, isAsk, paper, question }: { state: Exclude<AnalysisState, { status: 'choose' }>; isAsk: boolean; paper: boolean; question: string | null }) {
  if (state.status === 'loading') {
    const fallback = isAsk ? (paper ? '正在结合本篇上下文回答…' : '正在结合本讲上下文回答…') : '正在结合本讲上下文分析…';
    return (
      <div className="analysis-body" aria-busy="true">
        {isAsk && question ? <p className="analysis-question">{question}</p> : null}
        <Ticker activities={state.activities} thinking={!!state.thinking} fallback={fallback} />
        <div className="analysis-skeleton">
          <span style={{ width: 170, height: 16 }} />
          <span style={{ width: '100%' }} /><span style={{ width: '94%' }} /><span style={{ width: '78%' }} />
          <span style={{ width: 120, marginTop: 14 }} /><span style={{ width: '97%' }} />
        </div>
      </div>
    );
  }
  const p: Parts = state.parts;
  if (state.status === 'error' && !hasContent(state)) return null;
  const at = writing(state);
  return (
    <div className="analysis-body" aria-live="polite" aria-busy={state.status === 'streaming'}>
      {isAsk && question ? <p className="analysis-question">{question}</p> : null}
      <Lookups activities={state.activities} />
      {p.title ? <h3 className={cn('analysis-title', at === 'title' && 'caret')}><MathText text={p.title} /></h3> : null}
      {p.concept ? <p className={cn('analysis-concept', at === 'concept' && 'caret')}><MathText text={p.concept} /></p> : null}
      {p.explanation ? (
        <>
          {!isAsk ? <div className="analysis-label">概念解释</div> : null}
          <div className={cn('analysis-explanation', at === 'explanation' && 'caret')}>
            <LazyMarkdown math text={p.explanation} components={state.status === 'done' ? finishedParts : streamingParts} />
          </div>
        </>
      ) : null}
      {state.status === 'streaming' && state.awaitingText ? (
        <Ticker activities={state.activities} thinking={!!state.thinking} />
      ) : null}
    </div>
  );
}

// Choose asks how much of a long lesson to send (#131): the sections
// around the selection by default, or the whole lesson while it fits.
function Choose({ length, choice, onChange }: { length: LessonLength; choice: Length; onChange: (l: Length) => void }) {
  const options: { id: Length; title: string; note: string; disabled?: boolean }[] = [
    { id: 'related', title: '只看相关小节', note: '选区所在小节、相邻小节和本讲小节目录' },
    length.full
      ? { id: 'full', title: '完整正文', note: '分析更完整，但更慢、更耗积分' }
      : { id: 'full', title: '完整正文', note: '超过了模型能读的长度，不能选', disabled: true },
  ];
  return (
    <div className="analysis-body">
      <p className="analysis-lead">这一讲比较长（约 {length.chars >= 10000 ? `${(length.chars / 10000).toFixed(1)} 万` : Math.round(length.chars / 100) * 100} 字）。选择这次分析要放入多少正文：</p>
      <div className="length-options" role="radiogroup" aria-label="正文长度">
        {options.map((o) => (
          <label key={o.id} className={cn('length-option', choice === o.id && 'checked', o.disabled && 'disabled')}>
            <input type="radio" name="length" value={o.id} checked={choice === o.id} disabled={o.disabled} onChange={() => onChange(o.id)} />
            <span className="length-option-title">{o.title}{o.id === 'related' ? <small>默认</small> : null}</span>
            <span className="length-option-note">{o.note}</span>
          </label>
        ))}
      </div>
    </div>
  );
}

// Notice says what goes to third-party services and what does not (#132);
// search is where searches go ('' or absent when the run has no web).
// On a paper, what goes is its section rather than the lesson.
export function Notice({ search, className, paper }: { search?: string; className?: string; paper?: boolean }) {
  return (
    <dl className={cn('notice', className)}>
      <dt>会发送</dt>
      <dd>{paper ? '选中的原文、所在节的全文、论文信息和节目录' : '选中的原文、本讲全文、课程名称和目录'}、你的提问和探索文档{search ? `；联网搜索时，搜索词会发给 ${search}` : ''}。</dd>
      <dt>不会发送</dt>
      <dd>你的标注、笔记和其他探索。</dd>
      <dt>使用自带模型时</dt>
      <dd>以上内容发到你自己配置的服务地址。</dd>
    </dl>
  );
}

// Credit names the service that wrote the answer; it opens the notice.
export function Credit({ provider, own, open, onToggle }: { provider?: string; own?: OwnModelsState; open: boolean; onToggle: () => void }) {
  return (
    <button type="button" className="analysis-credit" aria-expanded={open} aria-controls="analysis-notice" onClick={onToggle}>
      {creditLine(provider, own)}{open ? <ChevronUp /> : <ChevronDown />}
    </button>
  );
}

// Foot ends the popover: credit (the service that wrote the answer) on the
// left, what can be done on the right: 固定探索 once the answer is done,
// 重试 after an error.
function Foot({ state, isAsk, pinning, onRetry, onPin, children: credit }: {
  state: Exclude<AnalysisState, { status: 'choose' }>; isAsk: boolean; pinning: Pinning; onRetry: () => void; onPin: (analysisId: string) => void; children: ReactNode;
}) {
  const failure = state.status === 'error'
    ? { message: state.message, ...(state.refusal ?? { title: isAsk ? '回答没能完成' : '分析没能完成', retry: true }) }
    : pinning.status === 'refused' ? pinning : null;
  if (failure) {
    const { title, message, retry } = failure;
    return (
      <>
        <div className={cn('analysis-error', hasContent(state) && 'after-content')} role="alert">
          <div className="analysis-error-title">{title}</div>
          <div className="analysis-error-text">{message}</div>
        </div>
        <div className="analysis-foot">
          {credit}
          {retry ? <button type="button" className="analysis-retry" onClick={onRetry}><RotateCcw />重试</button> : null}
        </div>
      </>
    );
  }
  return (
    <>
      {state.status === 'done' && state.noWeb ? <p className="analysis-no-web" role="status">这次没有拿到网络结果</p> : null}
      <div className="analysis-foot">
        {credit}
        {state.status === 'streaming' ? <span>生成中… Esc 关闭</span> : null}
        {state.status === 'done' && state.analysisId ? (
          <Button size="sm" variant="default" disabled={pinning.status === 'pinning'} onClick={() => onPin(state.analysisId!)}>
            <Pin />{pinning.status === 'pinning' ? '固定中…' : '固定探索'}
          </Button>
        ) : null}
      </div>
    </>
  );
}
