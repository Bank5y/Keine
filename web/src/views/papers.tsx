import { useEffect, useRef, useState, type FormEvent } from 'react';
import { FilePlus2, Search } from 'lucide-react';
import { BackToTop } from '@/components/back-to-top';
import { Empty, ErrorBox, PageHead } from '@/components/common';
import { Facet } from '@/components/facet';
import { FilterBar, FilterButton } from '@/components/filter-button';
import { Hit } from '@/components/page-search';
import { Tabs } from '@/components/tabs';
import { Button } from '@/components/ui/button';
import { Dialog } from '@/components/ui/dialog';
import { Input } from '@/components/ui/input';
import { api, ApiError } from '@/lib/api';
import { authorLine, day, libraryQuery, readPaperFilter, type Category, type PaperDetail, type PaperSort, type PaperSummary, type PaperTab } from '@/lib/papers';
import { DifficultyBadge } from '@/components/difficulty';
import { Link, navigate, setParam, useSearch } from '@/lib/router';
import { useNarrow } from '@/lib/use-narrow';

const SORTS: [string, string][] = [['added', '最近添加'], ['submitted', '最近提交']];
// a page of the list: the next one loads once the reader scrolls near its end
const PAGE = 10;
type PaperPage = { papers: PaperSummary[]; total: number; categories?: Category[] };
const fetchPage = (tab: PaperTab, f: { q: string; category: string; sort: PaperSort }, offset: number) =>
  api<PaperPage>('GET', (tab === 'mine' ? '/api/my/papers?' : '/api/papers?' + libraryQuery(f) + '&') + `limit=${PAGE}&offset=${offset}`);

// PapersView is the 论文 tab: the paper library everyone shares, and the
// reader's own papers.
export function PapersView() {
  const narrow = useNarrow();
  const { tab, q: text, category, sort } = readPaperFilter(useSearch());
  const [q, setQ] = useState(() => text.trim());
  const [papers, setPapers] = useState<PaperSummary[] | null>(null);
  const [total, setTotal] = useState(0);
  const [more, setMore] = useState(false);
  const [categories, setCategories] = useState<Category[]>([]);
  const [err, setErr] = useState('');
  const [adding, setAdding] = useState(false);
  const [end, setEnd] = useState<HTMLElement | null>(null);
  // the list being shown: a page that comes back for an earlier filter is dropped
  const list = useRef(0);

  useEffect(() => { const t = setTimeout(() => setQ(text.trim()), 250); return () => clearTimeout(t); }, [text]);
  useEffect(() => {
    const id = ++list.current;
    setPapers(null);
    setMore(false);
    fetchPage(tab, { q, category, sort }, 0).then((r) => {
      if (id !== list.current) return;
      setPapers(r.papers); setTotal(r.total); if (r.categories) setCategories(r.categories); setErr('');
    }).catch((e) => { if (id === list.current) setErr(e.message); });
  }, [tab, q, category, sort]);

  const hasMore = !!papers && papers.length < total;
  // the end of the list in sight (or within a screen of it): the next page.
  // Observing again after each page asks once more when the page did not
  // fill the screen.
  useEffect(() => {
    if (!end || !papers || !hasMore || more || err || typeof IntersectionObserver === 'undefined') return undefined;
    const io = new IntersectionObserver(([e]) => {
      if (!e.isIntersecting) return;
      io.disconnect();
      const id = list.current;
      setMore(true);
      fetchPage(tab, { q, category, sort }, papers.length).then((r) => {
        if (id !== list.current) return;
        // a paper added meanwhile shifts the pages: keep each paper once
        setPapers((ps) => { const seen = new Set(ps?.map((p) => p.id)); return [...(ps ?? []), ...r.papers.filter((p) => !seen.has(p.id))]; });
        setTotal(r.total);
      }).catch((e) => { if (id === list.current) setErr(e.message); }).finally(() => { if (id === list.current) setMore(false); });
    }, { rootMargin: '0px 0px 100% 0px' });
    io.observe(end);
    return () => io.disconnect();
  }, [end, papers, hasMore, more, err, tab, q, category, sort]);

  const library = tab === 'library';
  const filtered = library && !!(q || category);
  const categoryItems: [string, string][] = [['', '全部'], ...categories.map((c): [string, string] => [c.code, c.code])];
  const add = <Button size={narrow ? 'sm' : undefined} variant="default" onClick={() => setAdding(true)}><FilePlus2 />添加论文</Button>;
  return (
    <div className="page enter">
      {narrow ? <PageHead title="论文" actions={add} />
        : <PageHead kicker="Papers" title="论文" sub="按 arXiv 链接添加的论文, 全站共享。" actions={add} />}
      <Tabs<PaperTab> className="paper-tabs" value={tab} onChange={(v) => setParam('tab', v === 'library' ? '' : v)} items={[['library', '论文库'], ['mine', '我的论文']]} />
      {library && !narrow ? (
        <>
          <div className="searchbar">
            <Search />
            <input placeholder="搜索标题、译名、作者或摘要…" aria-label="搜索论文" value={text} onChange={(e) => setParam('q', e.target.value)} />
          </div>
          <div className="facets">
            {categories.length > 1 ? <Facet label="分类" value={category} onPick={(v) => setParam('category', v)} items={categoryItems} /> : null}
            <Facet label="排序" value={sort} onPick={(v) => setParam('sort', v === 'added' ? '' : v)} items={SORTS} />
          </div>
        </>
      ) : null}
      {library && narrow ? (
        <>
          <div className="searchbar">
            <Search />
            <input placeholder="搜索论文…" aria-label="搜索论文" value={text} onChange={(e) => setParam('q', e.target.value)} />
          </div>
          <FilterBar count={papers ? total : null} unit="篇论文">
            <FilterButton label="分类" value={category} options={categories.map((c) => ({ value: c.code, label: c.code }))} onChange={(v) => setParam('category', v)} />
            <FilterButton label="排序" value={sort === 'added' ? '' : sort} options={[{ value: 'submitted', label: '最近提交' }]} onChange={(v) => setParam('sort', v)} />
          </FilterBar>
        </>
      ) : null}
      {!narrow || !library ? <div className="result-bar"><span className="count">{papers ? <><b>{total}</b>篇论文</> : '正在整理…'}</span></div> : null}
      {err ? <ErrorBox message={err} /> : null}
      {papers && !papers.length ? (
        <Empty glyph={filtered ? '无' : '空'} title={filtered ? '没有符合条件的论文' : library ? '论文库还是空的' : '还没有你的论文'}>
          <div>{filtered ? '换个关键词或分类试试' : '点「添加论文」, 粘贴 arXiv 编号或链接'}</div>
        </Empty>
      ) : null}
      {papers && papers.length ? <div className="paper-list">{papers.map((p) => <PaperRow key={p.id} p={p} mark={library ? q : ''} />)}</div> : null}
      {hasMore ? <div ref={setEnd} className="list-more">{more ? '正在加载…' : null}</div> : null}
      {papers && papers.length > PAGE && !hasMore ? <div className="list-more">已经到底了</div> : null}
      <BackToTop />
      <AddPaperDialog open={adding} onClose={() => setAdding(false)} />
    </div>
  );
}

function PaperRow({ p, mark }: { p: PaperSummary; mark: string }) {
  return (
    <Link href={`/papers/${p.id}`} className="paper-row">
      <div className="pr-head">
        <div className="pr-titles">
          <h3 className="pr-title"><Hit text={p.title} q={mark} /></h3>
          {p.translatedTitle ? <div className="pr-translated"><Hit text={p.translatedTitle} q={mark} /></div> : null}
        </div>
        <DifficultyBadge score={p.difficulty} />
      </div>
      <div className="pr-authors"><Hit text={authorLine(p.authors)} q={mark} /></div>
      <div className="pr-facts">
        <span className="pr-id">arXiv:{p.arxivId}</span>
        {p.category.code ? <><span className="dot" /><span>{p.category.code}</span></> : null}
        <span className="dot" />
        <span>{day(p.submittedAt)}</span>
        <span className="dot" />
        <span className={p.sharing === 'personal' ? 'pr-licence personal' : 'pr-licence'}>{p.licenceName}</span>
        {p.withdrawn ? <span className="tag rejected">已撤回</span> : null}
        <DifficultyBadge score={p.difficulty} />
      </div>
    </Link>
  );
}

// AddPaperDialog takes an arXiv identifier or link and opens the paper's
// card: a new one, or the one already in the library.
function AddPaperDialog({ open, onClose }: { open: boolean; onClose: () => void }) {
  const [input, setInput] = useState('');
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState('');
  useEffect(() => { if (open) { setInput(''); setErr(''); } }, [open]);
  const submit = async (e: FormEvent) => {
    e.preventDefault();
    setBusy(true);
    try {
      const r = await api<{ paper: PaperDetail }>('POST', '/api/papers', { input });
      onClose();
      navigate(`/papers/${r.paper.id}`);
    } catch (ex) {
      setErr(ex instanceof ApiError ? ex.message : '添加失败');
    } finally {
      setBusy(false);
    }
  };
  return (
    <Dialog open={open} onOpenChange={(v) => { if (!v) onClose(); }} title="添加论文">
      <form onSubmit={submit} className="mt-4 space-y-3">
        <Input className="w-full" autoFocus placeholder="2210.03629 或 https://arxiv.org/abs/2210.03629" value={input} onChange={(e) => { setInput(e.target.value); setErr(''); }} aria-label="arXiv 编号或链接" aria-invalid={!!err} />
        {err ? <p className="text-sm text-danger" role="alert">{err}</p> : <p className="text-sm text-ink-3">支持 arXiv 编号, 以及 abs、pdf、html 链接; 总是取最新版本。</p>}
        <div className="flex justify-end gap-2">
          <Button type="button" variant="ghost" onClick={onClose}>取消</Button>
          <Button type="submit" variant="default" disabled={busy || !input.trim()}>{busy ? '正在查询 arXiv…' : '添加'}</Button>
        </div>
      </form>
    </Dialog>
  );
}
