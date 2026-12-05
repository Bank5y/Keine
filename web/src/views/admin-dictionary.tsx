import { useCallback, useEffect, useRef, useState, type ReactNode } from 'react';
import { Download, Upload } from 'lucide-react';
import { toast } from 'sonner';
import { Button } from '@/components/ui/button';
import { Dialog } from '@/components/ui/dialog';
import { api, ApiError, uploadFiles } from '@/lib/api';
import {
  DICTIONARY_ACCEPT,
  WIKTIONARY_ACCEPT,
  dictProgressRatio,
  dictStatusLine,
  pickDictionaryFiles,
  pickWiktionaryFile,
  wordnetStatusLine,
  type DictState,
  type WordNetState,
} from '@/lib/dictionary';
import { cn } from '@/lib/utils';

interface SourceSpec {
  title: string;
  intro: ReactNode;
  statePath: string;
  downloadPath: string;
  uploadPath: string;
  accept: string;
  multiple?: boolean;
  pickFiles: (picked: readonly File[]) => Record<string, File> | null;
  badPickMessage: string;
}

const ECDICT_SPEC: SourceSpec = {
  title: 'ECDICT 英汉词典',
  intro: (
    <>
      <p className="tab-intro">划词翻译查单词和词组优先使用 ECDICT 词典（MIT 许可）。词典约 60 MB，不打包进镜像，由服务器从 GitHub 下载后导入数据库；单词和词组的释义在本地从词典取得，不调用模型，不扣积分。</p>
      <p className="tab-intro" style={{ marginTop: -12 }}>
        服务器连不上 GitHub 时，可前往{' '}
        <a className="underline" href="https://github.com/skywind3000/ECDICT/releases" target="_blank" rel="noreferrer">ECDICT GitHub Release 页面</a>
        {' '}下载 <strong>Source code (zip)</strong> 或 <strong>Source code (tar.gz)</strong> 源码包直接上传（或上传 <code>ecdict.csv</code> 与可选的 <code>lemma.en.txt</code>）；请勿下载 <code>ecdict-sqlite-28.zip</code>、mdx、stardict 等格式包。
      </p>
    </>
  ),
  statePath: '/api/admin/dictionary',
  downloadPath: '/api/admin/dictionary/download',
  uploadPath: '/api/admin/dictionary/upload',
  accept: DICTIONARY_ACCEPT,
  multiple: true,
  pickFiles: (picked) => pickDictionaryFiles(picked),
  badPickMessage: '请选择 ECDICT 源码压缩包（.zip / .tar.gz）或 ecdict.csv（可同时选上 lemma.en.txt）',
};

const WIKTIONARY_SPEC: SourceSpec = {
  title: 'Wiktionary 英文补充词典',
  intro: (
    <p className="tab-intro">
      ECDICT 查不到时（新词、学术词等），补充查询来自 kaikki.org 的英文 Wiktionary（CC BY-SA 4.0 许可）。仅下载本词典时也可独立用于划词翻译；只有英文释义的词条同样显示。服务器可从 kaikki.org 下载并流式裁剪导入（约 3 GB），无法直连时可手动上传 <code>.jsonl</code> 或 <code>.jsonl.gz</code> 文件。
    </p>
  ),
  statePath: '/api/admin/dictionary/wiktionary',
  downloadPath: '/api/admin/dictionary/wiktionary/download',
  uploadPath: '/api/admin/dictionary/wiktionary/upload',
  accept: WIKTIONARY_ACCEPT,
  pickFiles: (picked) => {
    const file = pickWiktionaryFile(picked);
    return file ? { file } : null;
  },
  badPickMessage: '请选择 .jsonl 或 .jsonl.gz 格式的 Wiktionary 词典文件',
};

// AdminDictionary manages local dictionaries of selection translation:
//   - Layer 1a: ECDICT (MIT, #258, #281)
//   - Layer 1b: English Wiktionary from kaikki.org (CC BY-SA 4.0, #279)
//   - Layer 2: Open English WordNet (CC BY 4.0) + optional OMW Chinese
//     omw-cmn (Princeton WordNet-style open license, Copyright Francis Bond,
//     Shan Wang, Luís Morgado da Costa) (#280)
export function AdminDictionary() {
  return (
    <>
      <DictionarySection spec={ECDICT_SPEC} />
      <DictionarySection spec={WIKTIONARY_SPEC} />
      <WordNetSection />
    </>
  );
}

function DictionarySection({ spec }: { spec: SourceSpec }) {
  const [st, setSt] = useState<DictState | null>(null);
  // sending: the upload's own progress (0..1), before the server imports it
  const [sending, setSending] = useState<number | null>(null);
  const input = useRef<HTMLInputElement>(null);
  const load = useCallback(() => {
    void api<DictState>('GET', spec.statePath).then(setSt).catch(() => {});
  }, [spec.statePath]);
  useEffect(() => { load(); }, [load]);
  useEffect(() => {
    if (st?.state !== 'downloading') return undefined;
    const t = setTimeout(() => { load(); }, 1000);
    return () => clearTimeout(t);
  }, [st, load]);

  const fail = (ex: unknown) => toast.error(ex instanceof ApiError ? ex.message : '操作失败');
  const download = async () => {
    try { setSt(await api<DictState>('POST', spec.downloadPath)); } catch (ex) { fail(ex); }
  };
  const send = async (list: FileList | null) => {
    const picked = Array.from(list ?? []);
    if (picked.length === 0) return;
    const files = spec.pickFiles(picked);
    if (!files) { toast.error(spec.badPickMessage); return; }
    setSending(0);
    try {
      setSt(await uploadFiles<DictState>(spec.uploadPath, files, setSending));
    } catch (ex) { fail(ex); } finally { setSending(null); }
  };

  const busy = !st || st.state === 'downloading' || sending !== null;
  const ratio = dictProgressRatio(st, sending);
  const line = dictStatusLine(st, sending);
  return (
    <section className="dict-section">
      <h3 className="usage-h">{spec.title}</h3>
      {spec.intro}
      <div className="result-bar" style={{ marginTop: 0, marginBottom: 14 }}>
        <span className={cn('st', st?.state === 'ready' && sending === null ? 'ok' : st?.state === 'failed' && sending === null ? 'warn' : undefined)}>{line}</span>
        <div style={{ display: 'flex', gap: 8 }}>
          <Button size="sm" variant="outline" disabled={busy} onClick={() => input.current?.click()}><Upload />手动上传</Button>
          <Button size="sm" variant="default" disabled={busy} onClick={download}><Download />{st?.state === 'ready' ? '重新下载' : '下载词典'}</Button>
        </div>
        <input ref={input} type="file" accept={spec.accept} multiple={spec.multiple} hidden onChange={(e) => { void send(e.target.files); e.target.value = ''; }} />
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
  const ratio = dictProgressRatio(st, sending);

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
