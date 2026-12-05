import { useEffect, useMemo, useState, type FormEvent } from 'react';
import { Switch } from 'radix-ui';
import {
  ArrowLeft,
  Brain,
  Check,
  ChevronDown,
  Download,
  Eye,
  EyeOff,
  Globe,
  Loader2,
  Pencil,
  SlidersHorizontal,
  Trash2,
} from 'lucide-react';
import { toast } from 'sonner';
import { Button } from '@/components/ui/button';
import { Dialog } from '@/components/ui/dialog';
import { Input } from '@/components/ui/input';
import { ErrorBox } from '@/components/common';
import { ModelCombobox, type ModelComboboxOption } from '@/components/model-combobox';
import { ProviderIcon } from '@/components/provider-icons';
import { api, ApiError, type Problem } from '@/lib/api';
import {
  effectiveOwnProvider,
  emptyOwn,
  ownBody,
  ownFetchBody,
  ownForm,
  ownSearchChoices,
  ownSearchLabel,
  pickOwnProvider,
  selectOwnModel,
  switchOwnFormat,
  type OwnForm,
  type OwnModel,
  type OwnModelOptions,
  type OwnSearch,
} from '@/lib/own-model';
import {
  FORMAT_DESCS,
  lookupModelDefault,
  PROVIDER_TAGS,
  type Format,
  type ModelDefault,
  type Preset,
} from '@/lib/provider';
import { loadUser } from '@/lib/session';
import { cn } from '@/lib/utils';

interface FetchedUpstreamModel {
  id: string;
  defaults?: Partial<ModelDefault> | null;
}

type ModalMode =
  | { kind: 'pick' }
  | { kind: 'provider'; providerId: string }
  | { kind: 'edit' };

const problemsOf = (ex: ApiError): Problem[] =>
  ex.problems.map((p) => (typeof p === 'string' ? { message: p } : p));

// OwnModelSection is the reader's own model on the account page (ADR 0010,
// ADR 0020): graphical provider picker, 3 native protocols, upstream model
// fetch, official defaults, and thinking capability — single model per reader.
export function OwnModelSection() {
  const [saved, setSaved] = useState<OwnModel | null | undefined>(undefined);
  const [options, setOptions] = useState<OwnModelOptions>({ providers: [], formats: [] });
  const [loadErr, setLoadErr] = useState('');
  const [modal, setModal] = useState<ModalMode | null>(null);
  const [deleting, setDeleting] = useState(false);
  const [busyToggle, setBusyToggle] = useState(false);

  useEffect(() => {
    let alive = true;
    api<OwnModelOptions>('GET', '/api/me/own-model/options')
      .then((res) => { if (alive) setOptions(res); })
      .catch((e) => {
        if (alive) setLoadErr(e instanceof ApiError ? e.message : '读取服务商预设失败');
      });
    api<OwnModel>('GET', '/api/me/own-model')
      .then((m) => { if (alive) setSaved(m); })
      .catch((e) => {
        if (!alive) return;
        if (e instanceof ApiError && e.code === 'own_model_not_found') setSaved(null);
        else setLoadErr(e instanceof ApiError ? e.message : '读取自带模型失败');
      });
    return () => { alive = false; };
  }, []);

  async function toggleUse(on: boolean) {
    if (busyToggle) return;
    setBusyToggle(true);
    try {
      setSaved(await api<OwnModel>('PUT', '/api/me/own-model/use', { on }));
      void loadUser();
    } catch (ex) {
      toast.error(ex instanceof ApiError ? ex.message : '切换失败');
    } finally {
      setBusyToggle(false);
    }
  }

  async function remove() {
    try {
      await api('DELETE', '/api/me/own-model');
      setSaved(null);
      setDeleting(false);
      toast.success('已删除自带模型');
      void loadUser();
    } catch (ex) {
      toast.error(ex instanceof ApiError ? ex.message : '删除失败');
    }
  }

  const providerTitle = saved
    ? options.providers.find((p) => p.id === saved.provider)?.name ??
      options.formats.find((f) => f.id === saved.format)?.name ??
      saved.format
    : '';
  const savedLabel = saved ? (saved.displayName || saved.model) : '';

  return (
    <section className="me-section own-model" aria-labelledby="own-head">
      <div className="own-head">
        <div>
          <h2 id="own-head">自带模型</h2>
          <p>打开后，你的分析、问询、探索对话和报告都用自己的模型，不扣积分；出错时不会改用站点模型。</p>
        </div>
        {saved === null ? (
          <Button size="sm" variant="outline" onClick={() => setModal({ kind: 'pick' })}>
            选择服务商
          </Button>
        ) : null}
      </div>

      {loadErr ? <ErrorBox message={loadErr} /> : null}

      {saved ? (
        <div className={cn('own-card', saved.inUse && 'is-on')}>
          <div className="own-card-top">
            <label className="own-card-toggle">
              <Switch.Root
                className="switch"
                checked={saved.inUse}
                disabled={busyToggle}
                onCheckedChange={(v) => void toggleUse(v)}
                aria-label="使用自带模型"
              >
                <Switch.Thumb className="switch-thumb" />
              </Switch.Root>
              <span>
                <b>使用自带模型</b>
                <small>{saved.inUse ? '当前所有分析与探索对话正运行在你的自带模型上' : '已暂停，当前仍使用站内模型'}</small>
              </span>
            </label>
            <span className={cn('st', saved.inUse ? 'ok' : '')}>
              {saved.inUse ? '已启用' : '未启用'}
            </span>
          </div>

          <div className="own-card-model">
            <span className="model-provider-icon">
              <ProviderIcon id={saved.provider || 'custom'} size={16} />
            </span>
            <div className="min-w-0 flex-1">
              <div className="own-card-title">
                <strong title={savedLabel}>{savedLabel}</strong>
              </div>
              <div className="own-card-meta">
                <span>{saved.model}</span>
                <span>·</span>
                <span>{providerTitle}</span>
                <span>·</span>
                <span>{Math.round(saved.contextWindow / 1000)}k 上下文</span>
              </div>
              <div className="own-card-pills">
                <span className={cn('cap-pill', saved.search === 'off' ? 'muted' : 'ok')}>
                  <Globe size={11} />
                  {ownSearchLabel(saved.search)}
                </span>
                <span className={cn('cap-pill', saved.supportsThinking ? 'ok' : 'muted')}>
                  <Brain size={11} />
                  {saved.supportsThinking ? '支持思考' : '不支持思考'}
                </span>
                {saved.keyLast4 ? <span className="own-key-tag">Key ····{saved.keyLast4}</span> : null}
                {saved.search === 'tavily' && saved.tavilyLast4 ? (
                  <span className="own-key-tag">Tavily ····{saved.tavilyLast4}</span>
                ) : null}
              </div>
            </div>
          </div>

          <div className="own-card-foot">
            <Button size="sm" variant="outline" onClick={() => setModal({ kind: 'edit' })}>
              <Pencil size={13} />
              编辑配置
            </Button>
            <Button size="sm" variant="ghost" onClick={() => setModal({ kind: 'pick' })}>
              更换服务商
            </Button>
            <Button size="sm" variant="destructive" className="ml-auto" onClick={() => setDeleting(true)}>
              <Trash2 size={13} />
              删除
            </Button>
          </div>
        </div>
      ) : saved === null ? (
        <div className="own-empty-picker">
          <div className="own-empty-label">选择一个官方服务商或自定义通道开始配置</div>
          <div className="own-provider-grid">
            {options.providers.map((p) => (
              <button
                key={p.id}
                type="button"
                className="own-provider-tile"
                onClick={() => setModal({ kind: 'provider', providerId: p.id })}
              >
                <span className="own-provider-tile-logo">
                  <ProviderIcon id={p.id} size={17} />
                </span>
                <span className="own-provider-tile-text">
                  <b>{p.name}</b>
                  <small>{p.models?.length ?? 0} 个预设</small>
                </span>
              </button>
            ))}
            <button
              type="button"
              className="own-provider-tile"
              onClick={() => setModal({ kind: 'provider', providerId: '' })}
            >
              <span className="own-provider-tile-logo">
                <ProviderIcon id="custom" size={17} />
              </span>
              <span className="own-provider-tile-text">
                <b>自定义</b>
                <small>三协议中转</small>
              </span>
            </button>
          </div>
        </div>
      ) : null}

      <small className="own-note">
        API Key 用服务器主密钥加密保存，页面仅显示末 4 位，管理员在管理页看不到（但请求从服务器发出）。保存前会通过安全网络边界执行一次流式连通性测试。
      </small>

      <OwnModelDialog
        mode={modal}
        saved={saved ?? null}
        presets={options.providers}
        formats={options.formats}
        onClose={() => setModal(null)}
        onSaved={(m) => {
          setSaved(m);
          setModal(null);
          void loadUser();
        }}
      />

      <Dialog open={deleting} onOpenChange={(v) => { if (!v) setDeleting(false); }} title="删除自带模型">
        <p>删除 <b>{savedLabel}</b> 后会同时关闭「使用自带模型」，后续运行将切回站内模型。</p>
        <div className="head-actions">
          <Button variant="outline" onClick={() => setDeleting(false)}>取消</Button>
          <Button variant="destructive" onClick={() => void remove()}>确认删除</Button>
        </div>
      </Dialog>
    </section>
  );
}

function OwnModelDialog({
  mode,
  saved,
  presets,
  formats,
  onClose,
  onSaved,
}: {
  mode: ModalMode | null;
  saved: OwnModel | null;
  presets: Preset[];
  formats: Format[];
  onClose: () => void;
  onSaved: (m: OwnModel) => void;
}) {
  const [step, setStep] = useState<'pick' | 'configure'>('pick');
  const [f, setF] = useState<OwnForm>(emptyOwn);
  const [showKey, setShowKey] = useState(false);
  const [showTavilyKey, setShowTavilyKey] = useState(false);
  const [advancedOpen, setAdvancedOpen] = useState(false);

  const [fetched, setFetched] = useState<FetchedUpstreamModel[]>([]);
  const [fetchedFromRemote, setFetchedFromRemote] = useState(false);
  const [fetching, setFetching] = useState(false);
  const [comboOpen, setComboOpen] = useState(false);

  const [err, setErr] = useState<{ message: string; problems?: Problem[] } | null>(null);
  const [busy, setBusy] = useState(false);
  const [portalEl, setPortalEl] = useState<HTMLDivElement | null>(null);

  useEffect(() => {
    if (!mode) return;
    setErr(null);
    setBusy(false);
    setShowKey(false);
    setShowTavilyKey(false);
    setAdvancedOpen(false);
    setComboOpen(false);
    setFetchedFromRemote(false);

    if (mode.kind === 'pick') {
      setStep('pick');
      setF(emptyOwn);
      setFetched([]);
    } else if (mode.kind === 'provider') {
      const p = presets.find((x) => x.id === mode.providerId);
      setF(pickOwnProvider(mode.providerId, presets));
      setFetched(p?.models?.length ? p.models.map((m) => ({ id: m.model, defaults: m })) : []);
      setStep('configure');
    } else if (saved) {
      const p = presets.find((x) => x.id === saved.provider);
      setF(ownForm(saved, presets));
      setFetched(p?.models?.length ? p.models.map((m) => ({ id: m.model, defaults: m })) : []);
      setStep('configure');
    }
  }, [mode, saved, presets]);

  const activePreset = presets.find((p) => p.id === f.provider);
  const effProvider = effectiveOwnProvider(f.provider, f.format, presets);
  const searchOpts = ownSearchChoices(f.format, effProvider);
  const editingSameSaved = Boolean(saved && mode?.kind === 'edit');
  const canKeepSavedKey = Boolean(saved?.keyLast4);
  const needsTavily = f.search === 'tavily' && !saved?.tavilyLast4 && !f.tavilyKey.trim();

  const comboOptions = useMemo<ModelComboboxOption[]>(() => {
    const seen = new Set<string>();
    const out: ModelComboboxOption[] = [];
    for (const item of fetched) {
      if (!item.id || seen.has(item.id)) continue;
      seen.add(item.id);
      const matched = Boolean(item.defaults || lookupModelDefault(presets, f.provider, item.id));
      out.push({ id: item.id, matched, defaults: item.defaults });
    }
    return out;
  }, [fetched, presets, f.provider]);

  function chooseProvider(id: string) {
    const p = presets.find((x) => x.id === id);
    setF(pickOwnProvider(id, presets));
    setFetched(p?.models?.length ? p.models.map((m) => ({ id: m.model, defaults: m })) : []);
    setFetchedFromRemote(false);
    setShowKey(false);
    setShowTavilyKey(false);
    setAdvancedOpen(false);
    setComboOpen(false);
    setErr(null);
    setStep('configure');
  }

  async function fetchModels() {
    setFetching(true);
    setErr(null);
    try {
      const res = await api<{ models: FetchedUpstreamModel[] }>(
        'POST',
        '/api/me/own-model/fetch',
        ownFetchBody(f, presets),
      );
      const list = res.models ?? [];
      setFetched(list);
      setFetchedFromRemote(true);
      if (list.length > 0) setComboOpen(true);
      toast.success(`已拉取 ${list.length} 个可用模型，可在下拉框中选择`);
    } catch (ex) {
      setErr({ message: ex instanceof ApiError ? ex.message : '拉取模型列表失败' });
    } finally {
      setFetching(false);
    }
  }

  async function submit(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    setErr(null);
    setComboOpen(false);
    try {
      const m = await api<OwnModel>('PUT', '/api/me/own-model', ownBody(f, presets));
      toast.success('连通性测试通过，已保存自带模型');
      onSaved(m);
    } catch (ex) {
      if (ex instanceof ApiError) {
        setErr({ message: ex.message, problems: problemsOf(ex) });
      } else {
        setErr({ message: '保存失败' });
      }
      setBusy(false);
    }
  }

  const formatName = formats.find((x) => x.id === f.format)?.name ?? f.format;
  const title =
    step === 'pick'
      ? '配置自带模型 · 选择服务商'
      : editingSameSaved
        ? `编辑自带模型 · ${saved?.displayName || saved?.model}`
        : `配置 ${activePreset?.name ?? '自定义'} 自带模型`;
  const subtitle =
    step === 'pick'
      ? '选择 8 家官方服务商或自定义通道，自动套用推荐协议与官方默认参数'
      : editingSameSaved
        ? `${formatName}${saved?.keyLast4 ? ` · 已存 Key ····${saved.keyLast4}` : ' · 未保存 Key'}`
        : '填写凭证与请求地址，点击「拉取模型」可直接选择并自动回填默认能力';

  const canSubmit = !busy && Boolean(f.baseUrl.trim()) && Boolean(f.model.trim()) && !needsTavily;

  return (
    <Dialog
      open={!!mode}
      onOpenChange={(v) => { if (!v && !busy) onClose(); }}
      title={title}
      subtitle={subtitle}
      wide="models"
      closeDisabled={busy}
    >
      <div ref={setPortalEl} className="model-portal-host" />
      {step === 'pick' ? (
        <>
          <div className="modal-models-body">
            <div className="provider-card-grid">
              {presets.map((p) => (
                <button key={p.id} type="button" className="provider-card" onClick={() => chooseProvider(p.id)}>
                  <div className="provider-card-top">
                    <span className="provider-card-logo">
                      <ProviderIcon id={p.id} size={20} />
                    </span>
                    <span className="provider-card-proto">{formats.find((x) => x.id === p.format)?.name ?? p.format}</span>
                  </div>
                  <div className="provider-card-name">{p.name}</div>
                  <div className="provider-card-desc">{PROVIDER_TAGS[p.id] ?? p.baseUrl}</div>
                  <div className="provider-card-meta">内置 {p.models?.length ?? 0} 个预设模型</div>
                </button>
              ))}
              <button key="custom" type="button" className="provider-card" onClick={() => chooseProvider('')}>
                <div className="provider-card-top">
                  <span className="provider-card-logo">
                    <ProviderIcon id="custom" size={20} />
                  </span>
                  <span className="provider-card-proto">三协议兼容</span>
                </div>
                <div className="provider-card-name">自定义</div>
                <div className="provider-card-desc">中转站 · vLLM / LiteLLM / OpenRouter</div>
                <div className="provider-card-meta">支持自由切换三套上游格式</div>
              </button>
            </div>
          </div>
          <div className="modal-models-foot">
            <span className="modal-models-foot-note">每位读者可保存 1 个个人自带模型，无需配置计费费率</span>
            <div className="modal-models-foot-acts">
              <Button type="button" variant="outline" onClick={onClose}>取消</Button>
            </div>
          </div>
        </>
      ) : (
        <form onSubmit={submit} className="model-form modal-models-form">
          <div className="modal-models-body">
            <div className="provider-selected-bar">
              <div className="provider-selected-info">
                <span className="provider-selected-icon">
                  <ProviderIcon id={f.provider || 'custom'} size={17} />
                </span>
                <div className="min-w-0">
                  <strong>{activePreset?.name ?? '自定义'}</strong>
                  <span>{PROVIDER_TAGS[f.provider] ?? '自定义端点或中转服务'}</span>
                </div>
              </div>
              <Button size="sm" variant="ghost" type="button" onClick={() => setStep('pick')}>
                <ArrowLeft size={13} />
                更换服务商
              </Button>
            </div>

            <div className="model-conn-grid">
              <div className="field">
                <label htmlFor="own-name">名称（供应商标识）</label>
                <Input
                  id="own-name"
                  className="h-10"
                  placeholder="例如：OpenAI"
                  value={f.providerName}
                  onChange={(e) => setF((x) => ({ ...x, providerName: e.target.value }))}
                />
                <span className="hint">用于展示「供应商/模型名称」标识，便于区分当前生效模型。</span>
              </div>

              <div className="field">
                <label htmlFor="own-key">API Key</label>
                <div className="key-input-wrap">
                  <Input
                    id="own-key"
                    type={showKey ? 'text' : 'password'}
                    autoComplete="off"
                    className="h-10 w-full pr-10 font-mono"
                    value={f.key}
                    onChange={(e) => setF((x) => ({ ...x, key: e.target.value }))}
                    placeholder={
                      canKeepSavedKey
                        ? `已保存 ····${saved?.keyLast4}，留空则不改`
                        : '粘贴 API Key（无认证端点可留空）'
                    }
                  />
                  <button
                    type="button"
                    className="key-input-eye"
                    aria-label={showKey ? '隐藏 API Key' : '显示 API Key'}
                    onClick={() => setShowKey((v) => !v)}
                  >
                    {showKey ? <EyeOff size={15} /> : <Eye size={15} />}
                  </button>
                </div>
                <span className="hint">加密存库，仅本人可用，管理员不可见。</span>
              </div>

              <div className="field model-conn-full">
                <label htmlFor="own-url">请求地址</label>
                <Input
                  id="own-url"
                  className="h-10 font-mono"
                  placeholder={f.format === 'anthropic' ? 'https://api.anthropic.com' : 'https://api.example.com/v1'}
                  value={f.baseUrl}
                  onChange={(e) => setF((x) => ({ ...x, baseUrl: e.target.value }))}
                />
                <span className="hint">仅允许公网 HTTPS 地址（内网地址需部署者放行）。</span>
              </div>
            </div>

            <div className="model-adv">
              <button
                type="button"
                className="model-adv-toggle"
                aria-expanded={advancedOpen}
                onClick={() => setAdvancedOpen((v) => !v)}
              >
                <SlidersHorizontal size={13} />
                <span>高级选项</span>
                <span className="model-adv-pill">{formatName}</span>
                <ChevronDown size={14} className={cn('model-adv-chev', advancedOpen && 'open')} />
              </button>
              {advancedOpen ? (
                <div className="model-adv-body">
                  <div className="model-adv-desc">
                    切换上游协议格式（对接中转站时可用其他协议覆盖默认配置）
                  </div>
                  <div className="model-format-grid" role="radiogroup" aria-label="上游协议格式">
                    {formats.map((fmt) => {
                      const recommended = fmt.id === activePreset?.format;
                      const selected = f.format === fmt.id;
                      return (
                        <button
                          key={fmt.id}
                          type="button"
                          role="radio"
                          aria-checked={selected}
                          className={cn('model-format-card', selected && 'on')}
                          onClick={() => setF((x) => switchOwnFormat(x, fmt.id, formats, presets))}
                        >
                          <div className="model-format-head">
                            <b>{fmt.name}</b>
                            <span className="model-format-tags">
                              {recommended ? <span className="model-rec-badge">推荐</span> : null}
                              {selected ? <Check size={13} className="text-[var(--explore)]" /> : null}
                            </span>
                          </div>
                          <p>{FORMAT_DESCS[fmt.id] ?? fmt.baseUrl}</p>
                        </button>
                      );
                    })}
                  </div>
                </div>
              ) : null}
            </div>

            <div className="model-rows-head">
              <div className="model-rows-title">
                <span>模型配置</span>
                <small>单选 1 个模型，自动回填官方默认窗口、联网路线与思考能力</small>
              </div>
              <div className="model-rows-actions">
                <Button
                  type="button"
                  size="sm"
                  variant="outline"
                  disabled={fetching || !f.baseUrl.trim()}
                  title={!f.baseUrl.trim() ? '请先填写请求地址' : '经 SSRF 防护从上游拉取可用模型列表'}
                  onClick={() => void fetchModels()}
                >
                  {fetching ? <Loader2 size={13} className="animate-spin" /> : <Download size={13} />}
                  {fetching ? '拉取中…' : '拉取模型'}
                </Button>
              </div>
            </div>

            <div className="own-config-card">
              <div className="field">
                <label>模型（选择或输入模型 ID）</label>
                <ModelCombobox
                  value={f.model}
                  providerName={f.providerName}
                  options={comboOptions}
                  fetchedFromRemote={fetchedFromRemote}
                  portalContainer={portalEl}
                  open={comboOpen}
                  onOpenChange={setComboOpen}
                  onChange={(nextModel) => setF((x) => ({ ...x, model: nextModel }))}
                  onSelect={(opt) => setF((x) => selectOwnModel(x, opt.id, presets, opt.defaults))}
                  placeholder="选择或输入模型 ID"
                  ariaLabel="选择或输入自带模型"
                />
              </div>

              <div className="own-param-grid">
                <div className="field">
                  <label htmlFor="own-cw">上下文窗口 (token)</label>
                  <Input
                    id="own-cw"
                    inputMode="numeric"
                    className="h-9 font-mono"
                    placeholder="留空按 32000"
                    value={f.contextWindow}
                    onChange={(e) => setF((x) => ({ ...x, contextWindow: e.target.value }))}
                  />
                </div>

                <div className="field">
                  <label htmlFor="own-search">联网搜索路线</label>
                  <select
                    id="own-search"
                    className="model-select"
                    value={f.search}
                    onChange={(e) => setF((x) => ({ ...x, search: e.target.value as OwnSearch }))}
                  >
                    {searchOpts.map((c) => (
                      <option key={c.id} value={c.id}>{c.label}</option>
                    ))}
                  </select>
                </div>
              </div>

              {f.search === 'tavily' ? (
                <div className="field">
                  <label htmlFor="own-tavily">Tavily API Key</label>
                  <div className="key-input-wrap">
                    <Input
                      id="own-tavily"
                      type={showTavilyKey ? 'text' : 'password'}
                      autoComplete="off"
                      className="h-9 w-full pr-10 font-mono"
                      value={f.tavilyKey}
                      onChange={(e) => setF((x) => ({ ...x, tavilyKey: e.target.value }))}
                      placeholder={
                        saved?.tavilyLast4
                          ? `已保存 ····${saved.tavilyLast4}，留空则不改`
                          : 'tvly-…（填你自己的 Tavily key）'
                      }
                    />
                    <button
                      type="button"
                      className="key-input-eye"
                      aria-label={showTavilyKey ? '隐藏 Tavily Key' : '显示 Tavily Key'}
                      onClick={() => setShowTavilyKey((v) => !v)}
                    >
                      {showTavilyKey ? <EyeOff size={15} /> : <Eye size={15} />}
                    </button>
                  </div>
                </div>
              ) : null}

              <label className="own-think-row">
                <span className="own-think-text">
                  <b>支持思考</b>
                  <small>开启后，个人分析设置、问询与探索对话中的思考开关将可用，并按当次开关透传给该模型。</small>
                </span>
                <Switch.Root
                  className="switch"
                  checked={f.supportsThinking}
                  aria-label="支持思考"
                  onCheckedChange={(v) => setF((x) => ({ ...x, supportsThinking: v }))}
                >
                  <Switch.Thumb className="switch-thumb" />
                </Switch.Root>
              </label>
            </div>

            {err ? <ErrorBox message={err.message} problems={err.problems} /> : null}
          </div>

          <div className="modal-models-foot">
            <span className="modal-models-foot-note">
              {!f.baseUrl.trim()
                ? '请先填写请求地址'
                : !f.model.trim()
                  ? '请选择或输入模型 ID'
                  : needsTavily
                    ? '选择 Tavily 搜索需填写 Tavily key'
                    : f.search === 'tavily'
                      ? '保存前将测试模型连通性并验证 Tavily key'
                      : '保存前将通过 SSRF 防护测试模型流式与工具调用'}
            </span>
            <div className="modal-models-foot-acts">
              <Button type="button" variant="outline" onClick={onClose} disabled={busy}>
                取消
              </Button>
              <Button type="submit" variant="default" disabled={!canSubmit}>
                {busy ? <Loader2 size={14} className="animate-spin" /> : null}
                {busy ? '测试中…' : '测试并保存'}
              </Button>
            </div>
          </div>
        </form>
      )}
    </Dialog>
  );
}
