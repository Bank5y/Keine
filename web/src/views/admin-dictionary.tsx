import { useEffect, useRef, useState } from 'react';
import { Download, Upload } from 'lucide-react';
import { toast } from 'sonner';
import { Button } from '@/components/ui/button';
import { api, ApiError, uploadFiles } from '@/lib/api';
import { DICTIONARY_ACCEPT, pickDictionaryFiles } from '@/lib/dictionary';
import { formatBytes } from '@/lib/storage';
import { cn } from '@/lib/utils';

// Progress is how far a download or import under way has come (bytes of file;
// total 0: not known).
interface Progress { phase: 'download' | 'import'; file: string; done: number; total: number }
interface DictState { state: 'none' | 'downloading' | 'ready' | 'failed'; error?: string; entries: number; progress?: Progress }

// AdminDictionary downloads the dictionary of selection translation
// (#258): ECDICT, from GitHub into the database, about 60 MB; it is not in
// the image. Where GitHub cannot be reached, its files are uploaded by hand.
export function AdminDictionary() {
  const [st, setSt] = useState<DictState | null>(null);
  // sending: the upload's own progress (0..1), before the server imports it
  const [sending, setSending] = useState<number | null>(null);
  const input = useRef<HTMLInputElement>(null);
  const load = () => api<DictState>('GET', '/api/admin/dictionary').then(setSt).catch(() => {});
  useEffect(() => { void load(); }, []);
  useEffect(() => {
    if (st?.state !== 'downloading') return undefined;
    const t = setTimeout(() => { void load(); }, 1000);
    return () => clearTimeout(t);
  }, [st]);
  const fail = (ex: unknown) => toast.error(ex instanceof ApiError ? ex.message : '操作失败');
  const download = async () => {
    try { setSt(await api<DictState>('POST', '/api/admin/dictionary/download')); } catch (ex) { fail(ex); }
  };
  // send takes a .zip / .tar.gz source archive or ecdict.csv as entries
  // (plus optional lemma.en.txt as lemmas), told apart by extension.
  const send = async (list: FileList | null) => {
    const picked = Array.from(list ?? []);
    if (picked.length === 0) return;
    const files = pickDictionaryFiles(picked);
    if (!files) { toast.error('请选择 ECDICT 源码压缩包（.zip / .tar.gz）或 ecdict.csv（可同时选上 lemma.en.txt）'); return; }
    setSending(0);
    try {
      setSt(await uploadFiles<DictState>('/api/admin/dictionary/upload', files, setSending));
    } catch (ex) { fail(ex); } finally { setSending(null); }
  };
  const busy = !st || st.state === 'downloading' || sending !== null;
  const p = st?.state === 'downloading' ? st.progress : undefined;
  const ratio = sending !== null ? sending : p && p.total > 0 ? Math.min(p.done / p.total, 1) : null;
  const line = sending !== null ? (sending < 1 ? `正在上传 ${Math.round(sending * 100)}%` : '上传完成，正在校验…')
    : !st ? '正在加载…'
      : st.state === 'ready' ? `已就绪 · ${st.entries.toLocaleString('zh-CN')} 个词条`
        : st.state === 'downloading' ? progressLine(p)
          : st.state === 'failed' ? `失败：${st.error || '未知原因'}` : '还没有下载';
  return (
    <>
      <p className="tab-intro">划词翻译查单词和词组用 ECDICT 词典（MIT 许可）。词典约 60 MB，不打包进镜像，由服务器从 GitHub 下载后导入数据库；单词和词组的释义在本地从词典取得，不调用模型，不扣积分。</p>
      <p className="tab-intro" style={{ marginTop: -12 }}>
        服务器连不上 GitHub 时，可前往{' '}
        <a className="underline" href="https://github.com/skywind3000/ECDICT/releases" target="_blank" rel="noreferrer">ECDICT GitHub Release 页面</a>
        {' '}下载 <strong>Source code (zip)</strong> 或 <strong>Source code (tar.gz)</strong> 源码包直接上传（或上传 <code>ecdict.csv</code> 与可选的 <code>lemma.en.txt</code>）；请勿下载 <code>ecdict-sqlite-28.zip</code>、mdx、stardict 等格式包。
      </p>
      <div className="result-bar" style={{ marginTop: 0, marginBottom: 14 }}>
        <span className={cn('st', st?.state === 'ready' && sending === null ? 'ok' : st?.state === 'failed' && sending === null ? 'warn' : undefined)}>{line}</span>
        <div style={{ display: 'flex', gap: 8 }}>
          <Button size="sm" variant="outline" disabled={busy} onClick={() => input.current?.click()}><Upload />手动上传</Button>
          <Button size="sm" variant="default" disabled={busy} onClick={download}><Download />{st?.state === 'ready' ? '重新下载' : '下载词典'}</Button>
        </div>
        <input ref={input} type="file" accept={DICTIONARY_ACCEPT} multiple hidden onChange={(e) => { void send(e.target.files); e.target.value = ''; }} />
      </div>
      {ratio !== null ? <div className="bar" style={{ marginTop: 0 }}><i style={{ width: `${Math.round(ratio * 100)}%` }} /></div> : null}
    </>
  );
}

function progressLine(p: Progress | undefined): string {
  if (!p) return '正在准备…';
  const amount = p.total > 0 ? `${formatBytes(p.done)} / ${formatBytes(p.total)}` : formatBytes(p.done);
  return p.phase === 'download' ? `正在下载 ${p.file} · ${amount}` : `正在导入数据库 · ${p.total > 0 ? `${Math.round((p.done / p.total) * 100)}%` : amount}`;
}
