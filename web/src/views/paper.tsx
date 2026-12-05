import { useEffect, useState } from 'react';
import { toast } from 'sonner';
import { ArrowLeft, BookOpen, Check, Download, ExternalLink, Languages, Play, RotateCw } from 'lucide-react';
import { Button } from '@/components/ui/button';
import { Empty } from '@/components/common';
import { Skeleton } from '@/components/skeleton';
import { api, ApiError } from '@/lib/api';
import { arxivURL, day, fetchingText, SHARING_NOTE, textSource, type PaperDetail, type TextStatus } from '@/lib/papers';
import { Link, navigate } from '@/lib/router';
import { useLookupMode, useUser } from '@/lib/session';
import { estimateText, failureText, progress, statusText, translating, type TranslationView } from '@/lib/translation';
import { Confirm } from '@/components/confirm';
import { AssessmentPanel } from '@/components/difficulty';
import type { AssessmentView } from '@/lib/assessment';

// PaperView is a paper's card: what arXiv says of it (as its abstract page
// does), its licence and what Keine may share of it.
export function PaperView({ id }: { id: number }) {
  const [p, setP] = useState<PaperDetail | null>(null);
  const [text, setText] = useState<TextStatus | null>(null);
  const [assessment, setAssessment] = useState<AssessmentView | null>(null);
  const [err, setErr] = useState('');
  useEffect(() => {
    setP(null);
    api<{ paper: PaperDetail; text: TextStatus; assessment: AssessmentView }>('GET', `/api/papers/${id}`)
      .then((r) => { setP(r.paper); setText(r.text); setAssessment(r.assessment); setErr(''); }).catch((e) => setErr(e.message));
  }, [id]);
  // while the text is on its way, ask again every few seconds
  useEffect(() => {
    if (!text || !fetchingText(text)) return;
    const t = setTimeout(() => {
      api<{ text: TextStatus; assessment: AssessmentView }>('GET', `/api/papers/${id}`).then((r) => { setText(r.text); setAssessment(r.assessment); }).catch(() => {});
    }, 3000);
    return () => clearTimeout(t);
  }, [id, text]);
  const ask = async () => {
    try { setText((await api<{ text: TextStatus }>('POST', `/api/papers/${id}/text`)).text); } catch (ex) { toast.error(ex instanceof ApiError ? ex.message : '操作失败'); }
  };

  const back = <Link className="back" href="/papers"><ArrowLeft />论文</Link>;
  if (err) return <div className="page enter">{back}<Empty glyph="阙" title="打不开这篇论文"><div>{err}</div></Empty></div>;
  if (!p) return <div className="page enter">{back}<div className="mt-6 space-y-4"><Skeleton className="h-8 w-2/3" />{Array.from({ length: 6 }).map((_, i) => <Skeleton key={i} className="h-4" />)}</div></div>;

  const kept = p.versions.find((v) => v.n === p.version);
  return (
    <div className="page enter paper-card with-side">
      {back}
      <div className="pc-id">arXiv:{p.arxivId}{kept ? <span>v{kept.n}</span> : null}</div>
      <h1>{p.title}</h1>
      {p.translatedTitle ? <p className="pc-translated">{p.translatedTitle}</p> : null}
      <p className="pc-authors">{p.authors.join(', ')}</p>
      <div className="tags">
        {p.categories.map((c, i) => <span key={c.code} className={i === 0 ? 'tag primary' : 'tag'} title={c.name}>{c.name ? `${c.name} (${c.code})` : c.code}</span>)}
        {p.withdrawn ? <span className="tag rejected">作者已撤回</span> : null}
      </div>
      {assessment ? <AssessmentPanel id={p.id} view={assessment} onChange={setAssessment} personal={p.sharing === 'personal'} textReady={text?.state === 'ready'} /> : null}
      {text ? <TextLine p={p} text={text} onAsk={ask} /> : null}
      {text && text.state !== 'none' ? (
        <div className="pc-actions">
          <Button variant="default" onClick={() => navigate(`/papers/${p.id}/read`)}><BookOpen />{p.reading.position ? '继续阅读' : '阅读'}</Button>
          {p.reading.read ? <span className="pc-read"><Check />已读</span> : null}
        </div>
      ) : null}
      {text?.state === 'ready' ? <TranslationPanel id={p.id} /> : null}
      <section className="pc-abstract">
        <h2>摘要</h2>
        <p>{p.abstract}</p>
      </section>
      <dl className="spec pc-spec">
        {p.comments ? <><dt>Comments</dt><dd>{p.comments}</dd></> : null}
        {p.journalRef ? <><dt>发表于</dt><dd>{p.journalRef}</dd></> : null}
        {p.reportNo ? <><dt>报告编号</dt><dd>{p.reportNo}</dd></> : null}
        {p.doi ? <><dt>DOI</dt><dd><a href={`https://doi.org/${p.doi}`} target="_blank" rel="noreferrer">{p.doi}</a></dd></> : null}
        <dt>许可证</dt>
        <dd>
          {p.licence ? <a href={p.licence} target="_blank" rel="noreferrer">{p.licenceName}</a> : p.licenceName}
          <div className="pc-sharing">{SHARING_NOTE[p.sharing]}</div>
        </dd>
      </dl>
      <section className="pc-history">
        <h2>提交历史</h2>
        <ol>
          {p.versions.map((v) => (
            <li key={v.n} className={v.n === p.version ? 'kept' : undefined}>
              <a href={arxivURL(p.arxivId, 'abs', v.n)} target="_blank" rel="noreferrer">v{v.n}</a>
              <span>{day(v.date)}</span>
              <span className="num">{v.size}</span>
              {v.n === p.version ? <span className="tag">本站版本</span> : null}
            </li>
          ))}
        </ol>
      </section>
      <div className="pc-links">
        <a href={arxivURL(p.arxivId)} target="_blank" rel="noreferrer"><ExternalLink />在 arXiv 查看</a>
        <a href={arxivURL(p.arxivId, 'pdf', p.version)} target="_blank" rel="noreferrer"><ExternalLink />PDF</a>
        <a href={arxivURL(p.arxivId, 'html', p.version)} target="_blank" rel="noreferrer"><ExternalLink />HTML</a>
      </div>
    </div>
  );
}

// TextLine tells where the reader's text stands: on its way, ready, not to
// be had, failed; a personal copy is fetched when the reader asks.
function TextLine({ p, text, onAsk }: { p: PaperDetail; text: TextStatus; onAsk: () => void }) {
  let line;
  switch (text.state) {
    case 'absent':
      line = <><span>正文只保存给你自己：第一次阅读时从 arXiv 获取一份。</span><Button size="sm" variant="ghost" onClick={onAsk}><Download />现在获取</Button></>;
      break;
    case 'queued': case 'fetching':
      line = <span className="pc-pending">正在从 arXiv 获取正文…</span>;
      break;
    case 'ready':
      line = <span>正文已就绪 · {textSource(text)}{text.personal ? ' · 只保存给你自己' : ''}</span>;
      break;
    case 'none':
      line = <span>arXiv 没有这篇论文的 HTML 版本，只能<a href={arxivURL(p.arxivId, 'pdf', p.version)} target="_blank" rel="noreferrer">在 arXiv 查看 PDF</a>。</span>;
      break;
    case 'failed':
      line = <><span className="pc-failed">获取正文失败：{text.error || '未知原因'}</span><Button size="sm" variant="ghost" onClick={onAsk}><RotateCw />重试</Button></>;
      break;
  }
  return <div className={'pc-text ' + text.state}>{line}</div>;
}

// TranslationPanel is the reader's full translation of the paper (#255):
// 翻译全文 with what it is expected to cost, then its progress by section,
// and once it is through, the units that could not be translated, each to
// retry. A paused translation is continued by its requester; an admin may
// translate it again at the site's cost.
function TranslationPanel({ id }: { id: number }) {
  const user = useUser();
  const mode = useLookupMode();
  const canTranslate = mode !== 'dict';
  const [v, setV] = useState<TranslationView | null>(null);
  const [busy, setBusy] = useState(false);
  const [redo, setRedo] = useState(false);
  const url = `/api/papers/${id}/translation`;
  const apiKey = `${user?.translationApi?.provider ?? ''}:${user?.translationApi?.configured ?? false}`;
  useEffect(() => { api<TranslationView>('GET', url).then(setV).catch(() => {}); }, [url, mode, apiKey]);
  useEffect(() => {
    if (!v || !translating(v.translation)) return;
    const t = setTimeout(() => { api<TranslationView>('GET', url).then(setV).catch(() => {}); }, 3000);
    return () => clearTimeout(t);
  }, [url, v]);
  const act = async (path: string) => {
    setBusy(true);
    try {
      const r = await api<TranslationView>('POST', url + path);
      setV((was) => ({ translation: r.translation, estimate: was?.estimate ?? null }));
    } catch (ex) {
      toast.error(ex instanceof ApiError ? ex.message : '操作失败');
    } finally {
      setBusy(false);
    }
  };
  if (!v) return null;
  const t = v.translation;
  if (t.state === 'none') {
    return (
      <div className="pc-text pc-translation">
        {v.estimate ? (
          <>
            <Button size="sm" variant="ghost" disabled={busy || !canTranslate} onClick={() => act('')}><Languages />翻译全文</Button>
            <span>{canTranslate ? `${estimateText(v.estimate)}${t.personal ? ' · 译文只保存给你自己' : ' · 译文全站共享'}` : '当前是普通路径，在「我的」里切到 AI 释义或外接翻译 API 后可用'}</span>
          </>
        ) : <span>{mode === 'api' ? '还没有配置外接翻译 API 的 key，在「我的」里填写后可翻译全文。' : '站点还没有配置翻译模型，暂时不能翻译全文。'}</span>}
      </div>
    );
  }
  const admin = user?.role === 'admin';
  return (
    <div className="pc-translation-box">
      <div className={'pc-text pc-translation ' + t.state}>
        <span className={translating(t) ? 'pc-pending' : t.state === 'paused' ? 'pc-failed' : undefined}>{statusText(t)}</span>
        {!t.personal && t.requestedBy ? <span>由 {t.requestedBy} 发起翻译</span> : null}
        {t.state === 'paused' && t.requester ? <Button size="sm" variant="ghost" disabled={busy} onClick={() => act('/continue')}><Play />继续</Button> : null}
        {t.state === 'paused' && !t.requester ? <span>等发起人继续</span> : null}
        {admin && t.state === 'done' ? (
          <Button size="sm" variant="ghost" disabled={busy} onClick={() => setRedo(true)}><RotateCw />重新翻译</Button>
        ) : null}
        <Confirm open={redo} title="重新翻译全文" confirm="重新翻译" onClose={() => setRedo(false)} onConfirm={async () => { await act('/redo'); setRedo(false); }}>
          现有译文会被清空并从头翻译，费用记在站点上。
        </Confirm>
      </div>
      {t.state !== 'done' ? (
        <ol className="pc-sections">
          {t.sections.filter((s) => s.total > 0).map((s) => (
            <li key={s.id}>
              <span>{s.title}</span>
              <progress max={1} value={progress(s)} />
              <span className="num">{s.done}/{s.total}</span>
            </li>
          ))}
        </ol>
      ) : null}
      {t.failedUnits.length > 0 && !translating(t) ? (
        <ul className="pc-failed-units">
          {t.failedUnits.map((u) => (
            <li key={u.id}>
              <span className="pc-failed" title={u.id}>{t.sections.find((s) => s.id === u.section)?.title ?? '标题'}中的一段：{failureText(u.error)}</span>
              <Button size="sm" variant="ghost" disabled={busy} onClick={() => act(`/units/${encodeURIComponent(u.id)}/retry`)}><RotateCw />重试</Button>
            </li>
          ))}
        </ul>
      ) : null}
    </div>
  );
}
