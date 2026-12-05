import { useCallback, useEffect, useRef, useState } from 'react';
import { Download, Upload } from 'lucide-react';
import { toast } from 'sonner';
import { Button } from '@/components/ui/button';
import { api, ApiError, uploadFiles } from '@/lib/api';
import {
  dictProgressRatio,
  dictStatusLine,
  pickEcdictFiles,
  pickWiktionaryFile,
  type DictState,
} from '@/lib/dictionary';
import { cn } from '@/lib/utils';

interface SourceSpec {
  title: string;
  intro: string;
  statePath: string;
  downloadPath: string;
  uploadPath: string;
  accept: string;
  multiple?: boolean;
  pickFiles: (list: FileList | null) => Record<string, File> | null;
  badPickMessage: string;
}

const ECDICT_SPEC: SourceSpec = {
  title: 'ECDICT（基础词典）',
  intro: '划词翻译查单词和词组优先使用 ECDICT 词典（MIT 许可）。词典约 60 MB，不打包进镜像，由服务器从 GitHub 下载后导入数据库；服务器连不上 GitHub 时，可以自己下载 ecdict.csv（以及可选的 lemma.en.txt）后在这里上传。单词和词组的释义在本地从词典取得，不调用模型，不扣积分。',
  statePath: '/api/admin/dictionary',
  downloadPath: '/api/admin/dictionary/download',
  uploadPath: '/api/admin/dictionary/upload',
  accept: '.csv,.txt,text/csv,text/plain',
  multiple: true,
  pickFiles: (list) => pickEcdictFiles(list),
  badPickMessage: '请选择 ecdict.csv（可同时选上 lemma.en.txt）',
};

const WIKTIONARY_SPEC: SourceSpec = {
  title: 'Wiktionary（英文补充词典）',
  intro: 'ECDICT 查不到时（新词、学术词等），补充查询来自 kaikki.org 的英文 Wiktionary（CC BY-SA 4.0 许可）。仅下载本词典时也可独立查词；只有英文释义的词条同样显示。服务器可从 kaikki.org 下载并流式裁剪导入（约 3 GB），无法直连时可手动上传 .jsonl 或 .jsonl.gz 文件。',
  statePath: '/api/admin/dictionary/wiktionary',
  downloadPath: '/api/admin/dictionary/wiktionary/download',
  uploadPath: '/api/admin/dictionary/wiktionary/upload',
  accept: '.jsonl,.gz,.jsonl.gz,application/gzip,application/x-gzip,application/json,text/plain',
  pickFiles: (list) => {
    const file = pickWiktionaryFile(list);
    return file ? { file } : null;
  },
  badPickMessage: '请选择 .jsonl 或 .jsonl.gz 格式的 Wiktionary 词典文件',
};

// AdminDictionary manages local dictionaries of selection translation
// (#258, #279): ECDICT (primary) and English Wiktionary (supplementary).
export function AdminDictionary() {
  return (
    <>
      <DictionarySection spec={ECDICT_SPEC} />
      <DictionarySection spec={WIKTIONARY_SPEC} />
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
    const picked = spec.pickFiles(list);
    if (!picked) { toast.error(spec.badPickMessage); return; }
    setSending(0);
    try {
      setSt(await uploadFiles<DictState>(spec.uploadPath, picked, setSending));
    } catch (ex) { fail(ex); } finally { setSending(null); }
  };

  const busy = !st || st.state === 'downloading' || sending !== null;
  const ratio = dictProgressRatio(st, sending);
  const line = dictStatusLine(st, sending);
  return (
    <section className="dict-section">
      <h3 className="usage-h">{spec.title}</h3>
      <p className="tab-intro">{spec.intro}</p>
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
