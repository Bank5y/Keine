import { useEffect, useState, type FormEvent } from 'react';
import { toast } from 'sonner';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { ErrorBox } from '@/components/common';
import { api, ApiError } from '@/lib/api';
import type { LookupMode } from '@/lib/lookup';
import { loadUser, useLookupMode } from '@/lib/session';
import {
  activeSummaryText, apiSaveBody, canSaveAPIForm, formForProvider, TRANSLATION_PROVIDERS,
  type DeepLTier, type TranslationAPIForm, type TranslationAPIProvider, type TranslationAPIState, type TranslationAPISummary,
} from '@/lib/translation-api';
import { cn } from '@/lib/utils';

const MODES: { id: LookupMode; label: string; note: string }[] = [
  { id: 'ai', label: 'AI 释义', note: '单词和词组由模型结合所在句子解释, 句子和全文由模型翻译; 用站点的模型时按用量扣积分, 打开了自带模型时用自带模型。积分不够或出错时改用本地词典。' },
  { id: 'api', label: '外接翻译 API', note: '用你自己的 DeepL、Google 翻译、微软 Translator 或有道智云翻译划词内容和论文全文, 不扣站点积分。未填 key、key 无效或额度用尽时回落到本地词典。' },
  { id: 'dict', label: '普通', note: '只查本地词典, 不扣积分。词典里没有的词查不到, 句子不翻译, 也不能翻译全文 (已有的全文译文照常可读)。' },
];

// LookupModeSection is 划词与翻译 on the account page (#276, #278): the path
// a reader's selections and full translations take.
export function LookupModeSection({ translationApi }: { translationApi?: TranslationAPISummary } = {}) {
  const mode = useLookupMode();
  async function choose(m: LookupMode) {
    if (m === mode) return;
    try {
      await api('PUT', '/api/me/lookup', { mode: m });
      await loadUser();
    } catch (ex) {
      toast.error(ex instanceof ApiError ? ex.message : '切换失败');
    }
  }
  return (
    <section className="me-section lookup-mode" aria-labelledby="lm-head">
      <h2 id="lm-head">划词与翻译</h2>
      <p>{MODES.find((m) => m.id === mode)?.note}</p>
      <div className="seg" role="radiogroup" aria-labelledby="lm-head">
        {MODES.map((m) => (
          <button key={m.id} type="button" role="radio" aria-checked={mode === m.id} className={cn(mode === m.id && 'on')} onClick={() => void choose(m.id)}>{m.label}</button>
        ))}
      </div>
      {mode === 'api' ? <TranslationAPIPanel initialSummary={translationApi} /> : null}
    </section>
  );
}

const DEEPL_TIERS: { id: DeepLTier; label: string }[] = [
  { id: 'free', label: 'Free（api-free.deepl.com）' },
  { id: 'pro', label: 'Pro（api.deepl.com）' },
];

function TranslationAPIPanel({ initialSummary }: { initialSummary?: TranslationAPISummary }) {
  const [st, setSt] = useState<TranslationAPIState | null>(null);
  const [f, setF] = useState<TranslationAPIForm>(() => formForProvider(null, 'deepl'));
  const [err, setErr] = useState('');
  const [statusNote, setStatusNote] = useState('');
  const [busy, setBusy] = useState(false);

  useEffect(() => {
    let alive = true;
    api<TranslationAPIState>('GET', '/api/me/translation-api').then((res) => {
      if (!alive) return;
      setSt(res);
      const initial: TranslationAPIProvider = res.activeProvider || 'deepl';
      setF(formForProvider(res, initial));
    }).catch((ex) => {
      if (alive) setErr(ex instanceof ApiError ? ex.message : '读取外接翻译配置失败');
    });
    return () => { alive = false; };
  }, []);

  function selectProvider(p: TranslationAPIProvider) {
    setErr('');
    setStatusNote('');
    setF(formForProvider(st, p));
  }

  async function save(e: FormEvent) {
    e.preventDefault();
    setErr('');
    setStatusNote('');
    setBusy(true);
    try {
      const next = await api<TranslationAPIState>('PUT', '/api/me/translation-api', apiSaveBody(f));
      setSt(next);
      setF(formForProvider(next, f.provider));
      setStatusNote(`已保存，${activeSummaryText(next)}`);
      toast.success('已保存外接翻译 API 配置');
      void loadUser();
    } catch (ex) {
      setErr(ex instanceof ApiError ? ex.message : '保存失败');
    } finally {
      setBusy(false);
    }
  }

  async function remove() {
    setErr('');
    setStatusNote('');
    setBusy(true);
    try {
      await api('DELETE', `/api/me/translation-api/${f.provider}`);
      const next = await api<TranslationAPIState>('GET', '/api/me/translation-api');
      setSt(next);
      setF(formForProvider(next, f.provider));
      setStatusNote('已删除该服务商配置');
      toast.success('已删除该服务商配置');
      void loadUser();
    } catch (ex) {
      setErr(ex instanceof ApiError ? ex.message : '删除失败');
    } finally {
      setBusy(false);
    }
  }

  const saved = st?.providers[f.provider];
  const initialNote = initialSummary?.configured ? `当前生效：${initialSummary.displayName || initialSummary.provider}` : '读取配置中…';
  const keyHint = saved?.configured ? `（已保存${saved.keyLast4 ? `，末 4 位 ${saved.keyLast4}` : ''}；留空不变）` : '';
  const secretHint = saved?.configured ? `（已保存${saved.secretLast4 ? `，末 4 位 ${saved.secretLast4}` : ''}；留空不变）` : '';
  const keyLabel = f.provider === 'youdao' ? `应用 ID（appKey）${keyHint}` : f.provider === 'microsoft' ? `Subscription Key${keyHint}` : `API Key${keyHint}`;

  return (
    <div className="tapi-panel">
      <p className="tapi-status" role="status">{statusNote || (st ? activeSummaryText(st) : initialNote)}</p>
      {st && !st.masterKey ? <ErrorBox message="服务器没有配置加密主密钥 (KEINE_MASTER_KEY)，暂时无法保存 API key。" /> : null}
      <form className="form-rows" onSubmit={save}>
        {err ? <ErrorBox message={err} /> : null}
        <div className="field">
          <label htmlFor="tapi-provider">翻译服务商</label>
          <select id="tapi-provider" className="select" value={f.provider} onChange={(e) => selectProvider(e.target.value as TranslationAPIProvider)}>
            {TRANSLATION_PROVIDERS.map((p) => (
              <option key={p.id} value={p.id}>
                {p.label}{st?.providers[p.id]?.configured ? (st.activeProvider === p.id ? '（当前生效）' : '（已配置）') : ''}
              </option>
            ))}
          </select>
        </div>
        {f.provider === 'deepl' ? (
          <div className="field">
            <label id="tapi-tier-label">接口类型</label>
            <div className="seg" role="radiogroup" aria-labelledby="tapi-tier-label">
              {DEEPL_TIERS.map((tier) => (
                <button key={tier.id} type="button" role="radio" aria-checked={f.deeplTier === tier.id} className={cn(f.deeplTier === tier.id && 'on')} onClick={() => setF((x) => ({ ...x, deeplTier: tier.id }))}>
                  {tier.label}
                </button>
              ))}
            </div>
          </div>
        ) : null}
        <div className="field">
          <label htmlFor="tapi-key">{keyLabel}</label>
          <Input id="tapi-key" type="password" autoComplete="off" value={f.key} onChange={(e) => setF((x) => ({ ...x, key: e.target.value }))} />
        </div>
        {f.provider === 'youdao' ? (
          <div className="field">
            <label htmlFor="tapi-secret">应用密钥（appSecret）{secretHint}</label>
            <Input id="tapi-secret" type="password" autoComplete="off" value={f.secret} onChange={(e) => setF((x) => ({ ...x, secret: e.target.value }))} />
          </div>
        ) : null}
        {f.provider === 'microsoft' ? (
          <div className="field">
            <label htmlFor="tapi-region">Region（可选，全球资源可留空）</label>
            <Input id="tapi-region" value={f.region} placeholder="例如 eastasia" onChange={(e) => setF((x) => ({ ...x, region: e.target.value }))} />
          </div>
        ) : null}
        <small className="own-note">key 用服务器的主密钥加密保存，页面上只显示末 4 位。请求由服务器代发，失败或未填 key 时划词会回落到本地词典。</small>
        <div className="form-foot">
          {saved?.configured ? <Button type="button" variant="ghost" disabled={busy} onClick={() => void remove()}>删除</Button> : null}
          <Button type="submit" variant="default" disabled={busy || !canSaveAPIForm(st, f)}>
            {busy ? '保存中…' : '保存'}
          </Button>
        </div>
      </form>
    </div>
  );
}
