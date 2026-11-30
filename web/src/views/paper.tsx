import { useEffect, useState } from 'react';
import { ArrowLeft, ExternalLink } from 'lucide-react';
import { Empty } from '@/components/common';
import { Skeleton } from '@/components/skeleton';
import { api } from '@/lib/api';
import { arxivURL, day, SHARING_NOTE, type PaperDetail } from '@/lib/papers';
import { Link } from '@/lib/router';

// PaperView is a paper's card: what arXiv says of it (as its abstract page
// does), its licence and what Keine may share of it.
export function PaperView({ id }: { id: number }) {
  const [p, setP] = useState<PaperDetail | null>(null);
  const [err, setErr] = useState('');
  useEffect(() => {
    setP(null);
    api<{ paper: PaperDetail }>('GET', `/api/papers/${id}`).then((r) => { setP(r.paper); setErr(''); }).catch((e) => setErr(e.message));
  }, [id]);

  const back = <Link className="back" href="/papers"><ArrowLeft />论文</Link>;
  if (err) return <div className="page enter">{back}<Empty glyph="阙" title="打不开这篇论文"><div>{err}</div></Empty></div>;
  if (!p) return <div className="page enter">{back}<div className="mt-6 space-y-4"><Skeleton className="h-8 w-2/3" />{Array.from({ length: 6 }).map((_, i) => <Skeleton key={i} className="h-4" />)}</div></div>;

  const kept = p.versions.find((v) => v.n === p.version);
  return (
    <div className="page enter paper-card">
      {back}
      <div className="pc-id">arXiv:{p.arxivId}{kept ? <span>v{kept.n}</span> : null}</div>
      <h1>{p.title}</h1>
      <p className="pc-authors">{p.authors.join(', ')}</p>
      <div className="tags">
        {p.categories.map((c, i) => <span key={c.code} className={i === 0 ? 'tag primary' : 'tag'} title={c.name}>{c.name ? `${c.name} (${c.code})` : c.code}</span>)}
        {p.withdrawn ? <span className="tag rejected">作者已撤回</span> : null}
      </div>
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
