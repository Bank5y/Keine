import { useEffect, useState } from 'react';
import { Download } from 'lucide-react';
import { toast } from 'sonner';
import { Button } from '@/components/ui/button';
import { api, ApiError } from '@/lib/api';
import { cn } from '@/lib/utils';

interface DictState { state: 'none' | 'downloading' | 'ready' | 'failed'; error?: string; entries: number }

// AdminDictionary downloads the dictionary of selection translation
// (#258): ECDICT, from GitHub into the database, about 60 MB; it is not in
// the image.
export function AdminDictionary() {
  const [st, setSt] = useState<DictState | null>(null);
  const load = () => api<DictState>('GET', '/api/admin/dictionary').then(setSt).catch(() => {});
  useEffect(() => { void load(); }, []);
  useEffect(() => {
    if (st?.state !== 'downloading') return undefined;
    const t = setTimeout(() => { void load(); }, 2000);
    return () => clearTimeout(t);
  }, [st]);
  const download = async () => {
    try { setSt(await api<DictState>('POST', '/api/admin/dictionary/download')); } catch (ex) { toast.error(ex instanceof ApiError ? ex.message : '操作失败'); }
  };
  const line = !st ? '正在加载…'
    : st.state === 'ready' ? `已就绪 · ${st.entries.toLocaleString('zh-CN')} 个词条`
      : st.state === 'downloading' ? '正在下载并导入…'
        : st.state === 'failed' ? `下载失败：${st.error || '未知原因'}` : '还没有下载';
  return (
    <>
      <p className="tab-intro">划词翻译查单词和词组用 ECDICT 词典（MIT 许可）。词典约 60 MB，不打包进镜像，由服务器从 GitHub 下载后导入数据库；单词和词组的释义在本地从词典取得，不调用模型，不扣积分。</p>
      <div className="result-bar" style={{ marginTop: 0, marginBottom: 14 }}>
        <span className={cn('st', st?.state === 'ready' ? 'ok' : st?.state === 'failed' ? 'warn' : undefined)}>{line}</span>
        <Button size="sm" variant="default" disabled={!st || st.state === 'downloading'} onClick={download}><Download />{st?.state === 'ready' ? '重新下载' : '下载词典'}</Button>
      </div>
    </>
  );
}
