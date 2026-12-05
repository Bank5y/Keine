import { useEffect, useRef, useState } from 'react';
import { Download, Upload } from 'lucide-react';
import { toast } from 'sonner';
import { Button } from '@/components/ui/button';
import { Dialog } from '@/components/ui/dialog';
import { api, ApiError, uploadFiles } from '@/lib/api';
import { DICTIONARY_ACCEPT, dictStatusLine, pickDictionaryFiles, wordnetStatusLine, type DictState, type WordNetState } from '@/lib/dictionary';
import { cn } from '@/lib/utils';

// AdminDictionary manages local dictionaries of selection translation:
//   - Layer 1: ECDICT (MIT, #258, #281)
//   - Layer 2: Open English WordNet (CC BY 4.0) + optional OMW Chinese
//     omw-cmn (Princeton WordNet-style open license, Copyright Francis Bond,
//     Shan Wang, Luís Morgado da Costa) (#280)
export function AdminDictionary() {
  return (
    <>
      <EcdictSection />
      <WordNetSection />
    </>
  );
}

function EcdictSection() {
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
  return (
    <section className="dict-section">
      <h3 className="usage-h">ECDICT 英汉词典</h3>
      <p className="tab-intro">划词翻译查单词和词组用 ECDICT 词典（MIT 许可）。词典约 60 MB，不打包进镜像，由服务器从 GitHub 下载后导入数据库；单词和词组的释义在本地从词典取得，不调用模型，不扣积分。</p>
      <p className="tab-intro">
        服务器连不上 GitHub 时，可前往{' '}
        <a className="underline" href="https://github.com/skywind3000/ECDICT/releases" target="_blank" rel="noreferrer">ECDICT GitHub Release 页面</a>
        {' '}下载 <strong>Source code (zip)</strong> 或 <strong>Source code (tar.gz)</strong> 源码包直接上传（或上传 <code>ecdict.csv</code> 与可选的 <code>lemma.en.txt</code>）；请勿下载 <code>ecdict-sqlite-28.zip</code>、mdx、stardict 等格式包。
      </p>
      <div className="result-bar" style={{ marginTop: 0, marginBottom: 14 }}>
        <span className={cn('st', st?.state === 'ready' && sending === null ? 'ok' : st?.state === 'failed' && sending === null ? 'warn' : undefined)}>{dictStatusLine(st, sending)}</span>
        <div style={{ display: 'flex', gap: 8 }}>
          <Button size="sm" variant="outline" disabled={busy} onClick={() => input.current?.click()}><Upload />手动上传</Button>
          <Button size="sm" variant="default" disabled={busy} onClick={download}><Download />{st?.state === 'ready' ? '重新下载' : '下载词典'}</Button>
        </div>
        <input ref={input} type="file" accept={DICTIONARY_ACCEPT} multiple hidden onChange={(e) => { void send(e.target.files); e.target.value = ''; }} />
      </div>
      {ratio !== null ? <div className="bar" style={{ marginTop: 0 }}><i style={{ width: `${Math.round(ratio * 100)}%` }} /></div> : null}
    </section>
  );
}

function WordNetSection() {
  const [st, setSt] = useState<WordNetState | null>(null);
  const [withOmw, setWithOmw] = useState(true);
  const [sending, setSending] = useState<number | null>(null);
  const [uploadOpen, setUploadOpen] = useState(false);
  const [oewnFiles, setOewnFiles] = useState<File[]>([]);
  const [omwFile, setOmwFile] = useState<File | null>(null);

  const load = () => api<WordNetState>('GET', '/api/admin/dictionary/wordnet').then(setSt).catch(() => {});
  useEffect(() => { void load(); }, []);
  useEffect(() => {
    if (st?.state !== 'downloading') return undefined;
    const t = setTimeout(() => { void load(); }, 1000);
    return () => clearTimeout(t);
  }, [st]);

  const fail = (ex: unknown) => toast.error(ex instanceof ApiError ? ex.message : '操作失败');
  const download = async () => {
    try { setSt(await api<WordNetState>('POST', '/api/admin/dictionary/wordnet/download', { omw: withOmw })); } catch (ex) { fail(ex); }
  };
  const submitUpload = async () => {
    if (oewnFiles.length === 0) {
      toast.error('请先选择 Open English WordNet 文件（.zip / .tar.gz / .tar.xz / .json）');
      return;
    }
    setUploadOpen(false);
    setSending(0);
    try {
      const files: Record<string, File | File[]> = { oewn: oewnFiles };
      if (omwFile) files.omw = omwFile;
      setSt(await uploadFiles<WordNetState>('/api/admin/dictionary/wordnet/upload', files, setSending));
      setOewnFiles([]);
      setOmwFile(null);
    } catch (ex) {
      fail(ex);
    } finally {
      setSending(null);
    }
  };

  const busy = !st || st.state === 'downloading' || sending !== null;
  const p = st?.state === 'downloading' ? st.progress : undefined;
  const ratio = sending !== null ? sending : p && p.total > 0 ? Math.min(p.done / p.total, 1) : null;

  return (
    <section className="dict-section">
      <h3 className="usage-h">WordNet 语义关系与词网</h3>
      <p className="tab-intro">在本地词典命中的基础上叠加同义词、反义词、上位词与下位词，也可在本地词典未收录时独立提供英文释义与词形还原。英文词网采用 Open English WordNet（CC BY 4.0 许可，约 10 MB）；可选附加 Open Multilingual Wordnet 中文词网（omw-cmn，WordNet-style 开源许可，Copyright Francis Bond, Shan Wang 等，约 0.5 MB），通过 ILI 跨语言对齐补充简体中文释义。</p>
      <label className="check" style={{ marginBottom: 12 }}>
        <input type="checkbox" checked={withOmw} disabled={busy} onChange={(e) => setWithOmw(e.target.checked)} />
        同时下载 OMW 中文词网（omw-cmn）
      </label>
      <div className="result-bar" style={{ marginTop: 0, marginBottom: 14 }}>
        <span className={cn('st', st?.state === 'ready' && sending === null ? 'ok' : st?.state === 'failed' && sending === null ? 'warn' : undefined)}>{wordnetStatusLine(st, sending)}</span>
        <div style={{ display: 'flex', gap: 8 }}>
          <Button size="sm" variant="outline" disabled={busy} onClick={() => setUploadOpen(true)}><Upload />手动上传</Button>
          <Button size="sm" variant="default" disabled={busy} onClick={download}><Download />{st?.state === 'ready' ? '重新下载' : '下载词库'}</Button>
        </div>
      </div>
      {ratio !== null ? <div className="bar" style={{ marginTop: 0 }}><i style={{ width: `${Math.round(ratio * 100)}%` }} /></div> : null}

      <Dialog open={uploadOpen} onOpenChange={(v) => { setUploadOpen(v); if (!v) { setOewnFiles([]); setOmwFile(null); } }} title="手动上传 WordNet">
        <div className="model-form">
          <div className="field">
            <label htmlFor="wn-oewn">Open English WordNet（必选）</label>
            <input id="wn-oewn" type="file" accept=".zip,.tar.gz,.tgz,.tar.xz,.txz,.json" multiple onChange={(e) => setOewnFiles(Array.from(e.target.files ?? []))} />
            <span className="hint">支持 english-wordnet-2025-json.zip（或 .tar.gz / .tar.xz / .json 文件）。</span>
          </div>
          <div className="field">
            <label htmlFor="wn-omw">OMW 中文词网 omw-cmn（可选）</label>
            <input id="wn-omw" type="file" accept=".tar.xz,.txz,.tar.gz,.tgz,.zip,.xml" onChange={(e) => setOmwFile(e.target.files?.[0] ?? null)} />
            <span className="hint">支持 omw-cmn-2.0.tar.xz（或 .tar.gz / .zip / omw-cmn.xml），通过 ILI 对齐中文义项。</span>
          </div>
        </div>
        <div className="head-actions">
          <Button onClick={() => setUploadOpen(false)}>取消</Button>
          <Button variant="default" disabled={oewnFiles.length === 0} onClick={() => void submitUpload()}>上传并导入</Button>
        </div>
      </Dialog>
    </section>
  );
}
