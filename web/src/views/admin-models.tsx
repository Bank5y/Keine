import { useEffect, useState, type FormEvent } from 'react';
import { Switch } from 'radix-ui';
import {
  AlertCircle,
  ArrowLeft,
  Brain,
  ChevronDown,
  ChevronRight,
  Download,
  Globe,
  Layers,
  Loader2,
  Plus,
  SlidersHorizontal,
  Trash2,
} from 'lucide-react';
import { toast } from 'sonner';
import { Button } from '@/components/ui/button';
import { Dialog } from '@/components/ui/dialog';
import { Input } from '@/components/ui/input';
import { Empty, ErrorBox } from '@/components/common';
import { ProviderIcon } from '@/components/provider-icons';
import { api, ApiError, type Problem } from '@/lib/api';
import {
  allowsFormat,
  createModelDraftRow,
  defaultModelDisplayName,
  draftRowToPayload,
  lookupModelDefault,
  mapBatchFailures,
  RATE_KEYS,
  routeChoice,
  searchLabel,
  searchRoutes,
  type Format,
  type ModelDefault,
  type ModelDraftRow,
  type Preset,
  type Rates,
  type SearchRoute,
} from '@/lib/provider';
import { problemText, TURN_NAMES, type AIProblem, type TurnKind } from '@/lib/ai';
import { Link } from '@/lib/router';
import { AdminEmbedding } from '@/views/admin-embedding';
import { AdminDictionary } from '@/views/admin-dictionary';
import { cn } from '@/lib/utils';

interface SiteModel {
  id: number;
  format: string;
  provider: string;
  baseUrl: string;
  model: string;
  displayName: string;
  contextWindow: number | null;
  maxOutput: number | null;
  rates: Rates | null;
  keyLast4: string;
  searchRoute: SearchRoute;
  search: SearchRoute;
  searchReady: boolean;
  supportsThinking: boolean;
}

interface TurnModel {
  modelId: number;
  thinking: boolean;
}

interface State {
  models: SiteModel[];
  turns: Record<TurnKind, TurnModel | null>;
  aiAvailable: boolean;
  problem: AIProblem | null;
  masterKey: boolean;
  providers: Preset[];
  formats: Format[];
  tavily: { set: boolean; keyLast4: string };
}

interface FetchedUpstreamModel {
  id: string;
  defaults?: Partial<ModelDefault> | null;
}

const TURNS: { kind: TurnKind; label: string; desc: string; personalControlled: boolean }[] = [
  { kind: 'analysis', label: TURN_NAMES.analysis, desc: '读者选中原文点「分析」或「问询」', personalControlled: true },
  { kind: 'followup', label: '探索对话', desc: '在探索对话里接着问与自由探索', personalControlled: true },
  { kind: 'report', label: TURN_NAMES.report, desc: '在探索对话里生成探索报告', personalControlled: false },
  { kind: 'concept_index', label: TURN_NAMES.concept_index, desc: '为课程版本建立概念索引', personalControlled: false },
  { kind: 'translation', label: TURN_NAMES.translation, desc: '论文全文翻译（不配置时不提供翻译，不影响探索助手）', personalControlled: false },
];

const RATE_FIELDS: [keyof Rates, string][] = [
  ['input', '输入'],
  ['cacheRead', '缓存命中'],
  ['cacheWrite', '缓存写入'],
  ['output', '输出'],
  ['search', '搜索'],
];

const FORMAT_DESCS: Record<string, string> = {
  openai: '经典 /chat/completions 兼容协议，绝大多数国产与中转服务支持。',
  openai_responses: 'OpenAI 官方推荐协议，支持原生 web_search 与推理摘要回传。',
  anthropic: 'Anthropic 官方协议，支持原生 web_search / web_fetch 与 thinking。',
};

const PROVIDER_TAGS: Record<string, string> = {
  deepseek: '内置 DeepSeek 搜索 · 支持思考',
  openai: 'Responses API 原生联网与推理',
  anthropic: 'Claude 原生搜索抓取 · Thinking',
  gemini: 'Google OpenAI 兼容 · 长上下文',
  glm: '智谱开放平台 · 混合推理',
  kimi: '月之暗面 Moonshot · 长上下文',
  minimax: 'MiniMax M2 系列 · 思维链兼容',
  qwen: '阿里云百炼 · Qwen3 系列',
};

const contextLabel = (m: SiteModel) => `${Math.round((m.contextWindow ?? 128000) / 1000)}k 上下文`;
const isZeroRates = (r: Rates) =>
  r.input === 0 && r.cacheRead === 0 && r.cacheWrite === 0 && r.output === 0 && r.search === 0;
const problemsOf = (ex: ApiError): Problem[] =>
  ex.problems.map((p) => (typeof p === 'string' ? { message: p } : p));

const VIEWS: ['models' | 'turns' | 'web' | 'embedding' | 'dictionary', string, string][] = [
  ['models', '/admin/models', '模型'],
  ['turns', '/admin/models/turns', '轮次'],
  ['web', '/admin/models/web', '联网'],
  ['embedding', '/admin/models/embedding', '嵌入'],
  ['dictionary', '/admin/models/dictionary', '词典'],
];

export function AdminModels({ path }: { path: string }) {
  const [st, setSt] = useState<State | null>(null);
  const [err, setErr] = useState('');
  const [editing, setEditing] = useState<SiteModel | 'new' | null>(null);
  const [deleting, setDeleting] = useState<SiteModel | null>(null);

  const load = () => api<State>('GET', '/api/admin/models').then(setSt).catch((e) => setErr(e.message));
  useEffect(() => {
    void load();
  }, []);

  async function setTurn(kind: TurnKind, modelId: number | null, thinking: boolean) {
    try {
      setSt(await api<State>('PUT', `/api/admin/turns/${kind}`, { modelId, thinking }));
    } catch (ex) {
      toast.error(ex instanceof ApiError ? ex.message : '保存失败');
    }
  }

  async function remove(m: SiteModel) {
    try {
      await api('DELETE', `/api/admin/models/${m.id}`);
      toast.success(`已删除 ${m.displayName}`);
      setDeleting(null);
      void load();
    } catch (ex) {
      toast.error(ex instanceof ApiError ? ex.message : '删除失败');
    }
  }

  const view = path.startsWith('/admin/models/turns')
    ? 'turns'
    : path.startsWith('/admin/models/web')
      ? 'web'
      : path.startsWith('/admin/models/embedding')
        ? 'embedding'
        : path.startsWith('/admin/models/dictionary')
          ? 'dictionary'
          : 'models';

  return (
    <>
      <nav className="seg models-seg" aria-label="模型设置">
        {VIEWS.map(([v, href, label]) => (
          <Link key={v} href={href} keepScroll className={cn(view === v && 'on')} aria-current={view === v ? 'page' : undefined}>
            {label}
          </Link>
        ))}
      </nav>
      {err ? <ErrorBox message={err} /> : null}
      {view === 'models' ? (
        <>
          <p className="tab-intro">分析、探索对话、探索报告、概念索引和论文翻译都用这里的模型。改费率只影响之后的运行，已记下的用量不变。</p>
          <div className="result-bar" style={{ marginTop: 0, marginBottom: 14 }}>
            <span className="count">{st ? <><b>{st.models.length}</b> 个模型</> : '正在加载…'}</span>
            <Button size="sm" variant="default" onClick={() => setEditing('new')}>
              <Plus size={14} />
              添加模型
            </Button>
          </div>
          {st && !st.models.length ? (
            <Empty title="还没有模型">点击「添加模型」，先选择服务商再拉取并批量配置模型。</Empty>
          ) : null}
          {st?.models.length ? (
            <div className="ledger">
              {st.models.map((m) => (
                <div className="model-row" key={m.id}>
                  <div className="min-w-0">
                    <div className="flex flex-wrap items-center gap-2">
                      <span className="model-provider-icon">
                        <ProviderIcon id={m.provider} size={15} />
                      </span>
                      <span className="name">{m.displayName}</span>
                      <span className={cn('cap-pill', m.supportsThinking ? 'ok' : 'muted')}>
                        <Brain size={11} />
                        {m.supportsThinking ? '支持思考' : '不支持思考'}
                      </span>
                    </div>
                    <div className="meta">
                      {m.model} · {st.providers.find((p) => p.id === m.provider)?.name ?? st.formats.find((x) => x.id === m.format)?.name ?? m.format} · {contextLabel(m)}
                    </div>
                    <div className={cn('meta', !m.searchReady && 'st warn')}>联网：{searchLabel(m)}</div>
                  </div>
                  {m.rates ? (
                    <div className="meta rates">
                      <div className="text-ink-2">
                        {isZeroRates(m.rates)
                          ? '按 0 计费（已配置，可直接被轮次选用）'
                          : `输入 ${m.rates.input} · 命中 ${m.rates.cacheRead} · 写入 ${m.rates.cacheWrite} · 输出 ${m.rates.output}`}
                      </div>
                      <div>{isZeroRates(m.rates) ? '可在编辑中微调费率' : `每百万 token · 搜索 ${m.rates.search} / 次`}</div>
                    </div>
                  ) : (
                    <div className="rates">
                      <span className="st warn">未配费率</span>
                      <div className="mt-1 text-xs text-ink-3">不能被轮次类型选用</div>
                    </div>
                  )}
                  <span className="meta key">{m.keyLast4 ? `Key ····${m.keyLast4}` : '没有 Key'}</span>
                  <span className="acts">
                    <Button size="sm" variant="ghost" onClick={() => setEditing(m)}>编辑</Button>
                    <Button size="sm" variant="ghost" onClick={() => setDeleting(m)}>删除</Button>
                  </span>
                </div>
              ))}
            </div>
          ) : null}
        </>
      ) : null}

      {view === 'turns' && st ? (
        <>
          <p className="tab-intro">
            翻译以外的四种轮次都选好模型后，AI 功能才对所有人出现。「分析」与「探索对话」的联网与思考控制已下放给用户个人开关，并受所选模型能力约束。
          </p>
          <div className="mb-4 flex flex-wrap items-baseline gap-x-5 gap-y-1">
            <span className={cn('st', st.aiAvailable ? 'ok' : 'warn')} style={{ fontSize: 13, fontWeight: 600 }}>
              {st.aiAvailable ? 'AI 已启用' : 'AI 未启用'}
            </span>
            <span className="text-[13px] text-ink-3">
              {st.aiAvailable ? '读者能在阅读页使用分析和探索' : problemText(st.problem) ?? '在这里检查配置。'}
            </span>
          </div>
          <div className="turns-table-wrap">
            <table className="turns-table">
              <thead>
                <tr>
                  <th scope="col">轮次</th>
                  <th scope="col">选用站内模型</th>
                  <th scope="col">模型能力</th>
                  <th scope="col">思考控制</th>
                </tr>
              </thead>
              <tbody>
                {TURNS.map((item) => {
                  const t = st.turns[item.kind];
                  const bound = t ? st.models.find((m) => m.id === t.modelId) ?? null : null;
                  return (
                    <tr key={item.kind}>
                      <td>
                        <div className="text-sm font-semibold">{item.label}</div>
                        <div className="text-xs text-ink-3">{item.desc}</div>
                      </td>
                      <td>
                        <select
                          className="select"
                          aria-label={`${item.label}用的模型`}
                          value={t?.modelId ?? ''}
                          onChange={(e) =>
                            setTurn(item.kind, e.target.value ? Number(e.target.value) : null, t?.thinking ?? false)
                          }
                        >
                          <option value="">未选择</option>
                          {st.models.map((m) => (
                            <option key={m.id} value={m.id} disabled={!m.rates}>
                              {m.displayName}
                              {m.rates ? '' : '（未配费率，不能选用）'}
                            </option>
                          ))}
                        </select>
                      </td>
                      <td>
                        {bound ? (
                          <div className="flex flex-wrap gap-1.5">
                            <span className={cn('cap-pill', bound.searchReady ? 'ok' : 'muted')}>
                              <Globe size={11} />
                              {searchLabel(bound)}
                            </span>
                            <span className={cn('cap-pill', bound.supportsThinking ? 'ok' : 'muted')}>
                              <Brain size={11} />
                              {bound.supportsThinking ? '支持思考' : '不支持思考'}
                            </span>
                          </div>
                        ) : (
                          <span className="text-xs text-ink-3">未绑定模型</span>
                        )}
                      </td>
                      <td>
                        {item.personalControlled ? (
                          <div className="turns-personal">
                            <Layers size={13} />
                            <span>个人控制</span>
                            <small>
                              {bound && !bound.supportsThinking
                                ? '（当前模型不支持思考，前端将禁用）'
                                : '（受模型能力约束）'}
                            </small>
                          </div>
                        ) : (
                          <label className="flex items-center gap-2.5 text-[13px]">
                            <Switch.Root
                              className="switch"
                              checked={t?.thinking ?? false}
                              disabled={!t}
                              onCheckedChange={(v) => t && setTurn(item.kind, t.modelId, v)}
                            >
                              <Switch.Thumb className="switch-thumb" />
                            </Switch.Root>
                            思考
                          </label>
                        )}
                      </td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </div>
          <div className="server-note">
            <b>论文难度初评固定关闭思考</b>
            <p>站点后台为新导入论文执行难度初评时固定关闭思考，不暴露开关。</p>
          </div>
        </>
      ) : null}

      {view === 'web' && st ? (
        <>
          <TavilyKey state={st.tavily} masterKey={st.masterKey} onSaved={setSt} />
          <h3 className="usage-h">各模型的联网路线</h3>
          {st.models.length ? (
            <div className="usage-table-wrap">
              <table className="usage-table routes-table">
                <thead>
                  <tr>
                    <th scope="col">模型</th>
                    <th scope="col">设置</th>
                    <th scope="col">实际路线</th>
                    <th scope="col">状态</th>
                  </tr>
                </thead>
                <tbody>
                  {st.models.map((m) => (
                    <tr key={m.id}>
                      <td className="who">{m.displayName}</td>
                      <td className="plan">{routeChoice(m.searchRoute)}</td>
                      <td className="plan">{m.searchReady ? searchLabel(m) : '—'}</td>
                      <td className="plan">
                        {m.searchReady ? (
                          <span className="st ok">可用</span>
                        ) : (
                          <span className="st warn">没有可用路线：配置 Tavily key，或在模型里选「不联网」</span>
                        )}
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          ) : (
            <Empty title="还没有模型" />
          )}
          <div className="server-note">
            <b>抓取网页从服务器发出</b>
            <p>模型需要读网页时，由 Keine 的服务器主动访问外部网站，而不是读者的浏览器。</p>
          </div>
        </>
      ) : null}

      {view === 'embedding' ? <AdminEmbedding /> : null}
      {view === 'dictionary' ? <AdminDictionary /> : null}

      <ModelDialog
        target={editing}
        masterKey={st?.masterKey ?? false}
        presets={st?.providers ?? []}
        formats={st?.formats ?? []}
        onClose={() => setEditing(null)}
        onDone={() => {
          setEditing(null);
          void load();
        }}
      />

      <Dialog open={!!deleting} onOpenChange={(v) => { if (!v) setDeleting(null); }} title="删除模型">
        <p>删除 <b>{deleting?.displayName}</b> 后不能恢复。正用于轮次类型的模型要先换掉。</p>
        <div className="head-actions">
          <Button onClick={() => setDeleting(null)}>取消</Button>
          <Button variant="default" onClick={() => deleting && remove(deleting)}>删除</Button>
        </div>
      </Dialog>
    </>
  );
}

function rowFromSiteModel(m: SiteModel, presets: Preset[]): ModelDraftRow {
  const catalog = lookupModelDefault(presets, m.provider, m.model);
  const zero = !m.rates || isZeroRates(m.rates);
  return {
    uid: `edit-${m.id}`,
    model: m.model,
    displayName: m.displayName,
    displayNameCustomized: true,
    contextWindow: m.contextWindow ? String(m.contextWindow) : '',
    maxOutput: m.maxOutput ? String(m.maxOutput) : '',
    searchRoute: m.searchRoute,
    supportsThinking: m.supportsThinking,
    rates: m.rates && !zero
      ? {
          input: String(m.rates.input),
          cacheRead: String(m.rates.cacheRead),
          cacheWrite: String(m.rates.cacheWrite),
          output: String(m.rates.output),
          search: String(m.rates.search),
        }
      : { input: '', cacheRead: '', cacheWrite: '', output: '', search: '' },
    officialRates: catalog?.rates ?? null,
    ratesMode: zero ? 'zero' : 'custom',
  };
}

function ModelDialog({
  target,
  masterKey,
  presets,
  formats,
  onClose,
  onDone,
}: {
  target: SiteModel | 'new' | null;
  masterKey: boolean;
  presets: Preset[];
  formats: Format[];
  onClose: () => void;
  onDone: () => void;
}) {
  const editing = target && target !== 'new' ? target : null;
  const [step, setStep] = useState<'pick' | 'configure'>('pick');
  const [providerId, setProviderId] = useState('');
  const [providerName, setProviderName] = useState('');
  const [format, setFormat] = useState('openai');
  const [baseUrl, setBaseUrl] = useState('');
  const [apiKey, setApiKey] = useState('');
  const [advancedOpen, setAdvancedOpen] = useState(false);

  const [fetched, setFetched] = useState<FetchedUpstreamModel[]>([]);
  const [fetching, setFetching] = useState(false);
  const [dropdownOpen, setDropdownOpen] = useState(false);
  const [manualModel, setManualModel] = useState('');

  const [draftRows, setDraftRows] = useState<ModelDraftRow[]>([]);
  const [expandedUid, setExpandedUid] = useState<string | null>(null);
  const [err, setErr] = useState<{ message: string; problems?: Problem[] } | null>(null);
  const [busy, setBusy] = useState(false);

  useEffect(() => {
    if (!target) return;
    setErr(null);
    setBusy(false);
    setAdvancedOpen(false);
    setDropdownOpen(false);
    setManualModel('');
    if (target === 'new') {
      setStep('pick');
      setProviderId('');
      setProviderName('');
      setFormat('openai');
      setBaseUrl('');
      setApiKey('');
      setFetched([]);
      setDraftRows([]);
      setExpandedUid(null);
    } else {
      setStep('configure');
      setProviderId(target.provider);
      setProviderName(target.displayName.includes('/') ? target.displayName.split('/')[0] : target.provider);
      setFormat(target.format);
      setBaseUrl(target.baseUrl);
      setApiKey('');
      setFetched([]);
      const row = rowFromSiteModel(target, presets);
      setDraftRows([row]);
      setExpandedUid(row.uid);
    }
  }, [target, presets]);

  const activePreset = presets.find((p) => p.id === providerId);

  function pickProvider(id: string) {
    const p = presets.find((x) => x.id === id);
    setProviderId(id);
    setProviderName(p?.displayName ?? '自定义');
    setFormat(p?.format ?? 'openai');
    setBaseUrl(p?.baseUrl ?? '');
    setApiKey('');
    setAdvancedOpen(false);
    setErr(null);
    setDropdownOpen(false);
    if (p?.models?.length) {
      setFetched(p.models.map((m) => ({ id: m.model, defaults: m })));
      const initialRow = createModelDraftRow(p.displayName, id, p.models[0].model, presets, p.models[0]);
      setDraftRows([initialRow]);
      setExpandedUid(null);
    } else {
      setFetched([]);
      setDraftRows([]);
      setExpandedUid(null);
    }
    setStep('configure');
  }

  function changeProviderName(next: string) {
    setProviderName(next);
    setDraftRows((rows) =>
      rows.map((r) => (r.displayNameCustomized ? r : { ...r, displayName: defaultModelDisplayName(next, r.model) })),
    );
  }

  function changeFormat(nextFmt: string) {
    setFormat(nextFmt);
    const routes = searchRoutes(nextFmt, activePreset && allowsFormat(activePreset, nextFmt) ? providerId : '');
    setDraftRows((rows) =>
      rows.map((r) => ({
        ...r,
        searchRoute: routes.some((x) => x.id === r.searchRoute) ? r.searchRoute : '',
      })),
    );
  }

  async function fetchModels() {
    setFetching(true);
    setErr(null);
    try {
      const effectiveProvider = activePreset && allowsFormat(activePreset, format) ? providerId : '';
      const res = await api<{ models: FetchedUpstreamModel[] }>('POST', '/api/admin/models/fetch', {
        format,
        provider: effectiveProvider,
        baseUrl: baseUrl.trim(),
        key: apiKey.trim(),
        ...(editing ? { modelId: editing.id } : {}),
      });
      setFetched(res.models ?? []);
      setDropdownOpen(true);
      toast.success(`已拉取 ${res.models?.length ?? 0} 个可用模型`);
    } catch (ex) {
      setErr({ message: ex instanceof ApiError ? ex.message : '拉取模型列表失败' });
    } finally {
      setFetching(false);
    }
  }

  function toggleModel(modelId: string, fetchedDef?: Partial<ModelDefault> | null) {
    if (editing) return;
    setErr(null);
    setDraftRows((rows) => {
      if (rows.some((r) => r.model === modelId)) {
        return rows.filter((r) => r.model !== modelId);
      }
      return [...rows, createModelDraftRow(providerName, providerId, modelId, presets, fetchedDef)];
    });
  }

  function addManual() {
    const clean = manualModel.trim();
    if (!clean) return;
    if (draftRows.some((r) => r.model === clean)) {
      toast.info(`${clean} 已在列表中`);
      setManualModel('');
      return;
    }
    const row = createModelDraftRow(providerName, providerId, clean, presets);
    setDraftRows((rows) => [...rows, row]);
    setManualModel('');
  }

  function updateRow(uid: string, patch: Partial<ModelDraftRow>) {
    setDraftRows((rows) => rows.map((r) => (r.uid === uid ? { ...r, ...patch, testError: undefined } : r)));
  }

  function updateRate(uid: string, key: keyof Rates, val: string) {
    setDraftRows((rows) =>
      rows.map((r) =>
        r.uid === uid ? { ...r, ratesMode: 'custom', rates: { ...r.rates, [key]: val } } : r,
      ),
    );
  }

  function applyOfficialRates(uid: string) {
    setDraftRows((rows) =>
      rows.map((r) => {
        if (r.uid !== uid || !r.officialRates) return r;
        const nextRates = { ...r.rates };
        for (const k of RATE_KEYS) nextRates[k] = String(r.officialRates[k]);
        return { ...r, ratesMode: 'official', rates: nextRates };
      }),
    );
  }

  function resetZeroRates(uid: string) {
    setDraftRows((rows) =>
      rows.map((r) =>
        r.uid === uid
          ? { ...r, ratesMode: 'zero', rates: { input: '', cacheRead: '', cacheWrite: '', output: '', search: '' } }
          : r,
      ),
    );
  }

  async function submit(e: FormEvent) {
    e.preventDefault();
    if (!draftRows.length) return;
    setBusy(true);
    setErr(null);
    setDraftRows((rows) => rows.map((r) => ({ ...r, testError: undefined })));
    const base = { format, provider: providerId, baseUrl, key: apiKey };

    try {
      if (editing) {
        const payload = draftRowToPayload(base, draftRows[0], presets);
        await api('PUT', `/api/admin/models/${editing.id}`, payload);
        toast.success(`已更新 ${payload.displayName}`);
      } else {
        const models = draftRows.map((r) => draftRowToPayload(base, r, presets));
        await api('POST', '/api/admin/models/batch', { models });
        toast.success(`并发测试全部通过，已添加 ${models.length} 个模型`);
      }
      onDone();
    } catch (ex) {
      if (ex instanceof ApiError) {
        if (ex.code === 'batch_model_test_failed' && ex.failures.length > 0) {
          setDraftRows((rows) => mapBatchFailures(rows, ex.failures));
          const firstBad = draftRows[ex.failures[0].index];
          if (firstBad) setExpandedUid(firstBad.uid);
        }
        setErr({ message: ex.message, problems: problemsOf(ex) });
      } else {
        setErr({ message: '保存失败' });
      }
      setBusy(false);
    }
  }

  const effectiveProviderForRoutes = activePreset && allowsFormat(activePreset, format) ? providerId : '';
  const routes = searchRoutes(format, effectiveProviderForRoutes);
  const title = editing
    ? `编辑「${editing.displayName}」`
    : step === 'pick'
      ? '添加模型 · 选择服务商'
      : `配置 ${activePreset?.name ?? '自定义'} 模型`;

  return (
    <Dialog open={!!target} onOpenChange={(v) => { if (!v && !busy) onClose(); }} title={title} wide="models">
      {step === 'pick' && !editing ? (
        <div className="model-wizard-pick">
          <p className="model-wizard-lead">
            先选择 8 家官方服务商或自定义通道，随后填好基础 4 项即可拉取模型列表并自动填充官方默认参数。
          </p>
          <div className="provider-card-grid">
            {presets.map((p) => (
              <button key={p.id} type="button" className="provider-card" onClick={() => pickProvider(p.id)}>
                <div className="provider-card-top">
                  <span className="provider-card-logo">
                    <ProviderIcon id={p.id} size={20} />
                  </span>
                  <span className="provider-card-proto">{formats.find((f) => f.id === p.format)?.name ?? p.format}</span>
                </div>
                <div className="provider-card-name">{p.name}</div>
                <div className="provider-card-desc">{PROVIDER_TAGS[p.id] ?? p.baseUrl}</div>
                <div className="provider-card-meta">内置 {p.models?.length ?? 0} 个预设模型</div>
              </button>
            ))}
            <button key="custom" type="button" className="provider-card" onClick={() => pickProvider('')}>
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
      ) : (
        <form onSubmit={submit} className="model-form">
          {!editing ? (
            <div className="provider-selected-bar">
              <div className="flex items-center gap-2.5 text-sm">
                <ProviderIcon id={providerId || 'custom'} size={18} />
                <strong>{activePreset?.name ?? '自定义'}</strong>
                <span className="text-xs text-ink-3">{PROVIDER_TAGS[providerId] ?? '自定义端点或中转服务'}</span>
              </div>
              <Button size="sm" variant="ghost" type="button" onClick={() => setStep('pick')}>
                <ArrowLeft size={13} />
                更换服务商
              </Button>
            </div>
          ) : null}

          <div className="grid grid-cols-1 gap-x-4 sm:grid-cols-2">
            {editing ? (
              <div className="field">
                <label htmlFor="mn">显示名称</label>
                <Input
                  id="mn"
                  placeholder="例如：OpenAI/gpt-5.4"
                  value={draftRows[0]?.displayName ?? ''}
                  onChange={(e) => draftRows[0] && updateRow(draftRows[0].uid, { displayName: e.target.value, displayNameCustomized: true })}
                />
                <span className="hint">站点内展示名称，如「供应商/模型名」。</span>
              </div>
            ) : (
              <div className="field">
                <label htmlFor="mn">名称（供应商标识）</label>
                <Input
                  id="mn"
                  placeholder="例如：OpenAI"
                  value={providerName}
                  onChange={(e) => changeProviderName(e.target.value)}
                />
                <span className="hint">用于自动生成「供应商/模型名」默认显示名称。</span>
              </div>
            )}
            <div className="field">
              <label htmlFor="mk">API Key</label>
              <Input
                id="mk"
                type="password"
                autoComplete="off"
                disabled={!masterKey}
                value={apiKey}
                onChange={(e) => setApiKey(e.target.value)}
                placeholder={
                  !masterKey
                    ? '不能保存 key'
                    : editing?.keyLast4
                      ? `已保存 ····${editing.keyLast4}，留空则不改`
                      : '粘贴 API Key（无认证端点可留空）'
                }
              />
              {masterKey ? (
                <span className="hint">加密存库，保存后只显示末 4 位。</span>
              ) : (
                <span className="hint warn">服务器未配置加密主密钥 (KEINE_MASTER_KEY)，无法保存 key。</span>
              )}
            </div>
            <div className="field">
              <label htmlFor="mu">请求地址</label>
              <Input
                id="mu"
                className="font-mono"
                placeholder={format === 'anthropic' ? 'https://api.anthropic.com' : 'https://api.example.com/v1'}
                value={baseUrl}
                onChange={(e) => setBaseUrl(e.target.value)}
              />
            </div>
            <div className="field">
              <label htmlFor="mm">{editing ? '模型名' : '模型列表'}</label>
              {editing ? (
                <Input
                  id="mm"
                  className="font-mono"
                  value={draftRows[0]?.model ?? ''}
                  onChange={(e) => draftRows[0] && updateRow(draftRows[0].uid, { model: e.target.value })}
                />
              ) : (
                <>
                  <div className="flex items-center gap-2">
                    <Button
                      type="button"
                      variant="outline"
                      disabled={fetching || !baseUrl.trim()}
                      onClick={() => void fetchModels()}
                    >
                      {fetching ? <Loader2 size={14} className="animate-spin" /> : <Download size={14} />}
                      拉取
                    </Button>
                    <button
                      type="button"
                      className="model-dropdown-btn"
                      aria-expanded={dropdownOpen}
                      onClick={() => setDropdownOpen((v) => !v)}
                    >
                      <span>已选 {draftRows.length} 个模型</span>
                      <ChevronDown size={14} />
                    </button>
                  </div>
                  {dropdownOpen ? (
                    <div className="model-dropdown-menu">
                      {fetched.length ? (
                        <div className="model-dropdown-list">
                          {fetched.map((item) => {
                            const checked = draftRows.some((r) => r.model === item.id);
                            const matched = Boolean(item.defaults || lookupModelDefault(presets, providerId, item.id));
                            return (
                              <label key={item.id} className={cn('model-dropdown-item', checked && 'on')}>
                                <input
                                  type="checkbox"
                                  checked={checked}
                                  onChange={() => toggleModel(item.id, item.defaults)}
                                />
                                <span className="font-mono">{item.id}</span>
                                <small>{matched ? '官方参数' : '默认参数'}</small>
                              </label>
                            );
                          })}
                        </div>
                      ) : (
                        <div className="mb-2 text-xs text-ink-3">点击「拉取」获取上游模型，或直接在下方手动添加。</div>
                      )}
                      <div className="flex gap-2">
                        <Input
                          id="mm"
                          className="h-9 font-mono"
                          placeholder="手动输入模型 ID，如 gpt-5.4"
                          value={manualModel}
                          onChange={(e) => setManualModel(e.target.value)}
                          onKeyDown={(e) => {
                            if (e.key === 'Enter') {
                              e.preventDefault();
                              addManual();
                            }
                          }}
                        />
                        <Button type="button" size="sm" variant="default" onClick={addManual}>
                          添加
                        </Button>
                      </div>
                    </div>
                  ) : null}
                </>
              )}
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
              <span className="model-adv-pill">{formats.find((f) => f.id === format)?.name ?? format}</span>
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
                    return (
                      <button
                        key={fmt.id}
                        type="button"
                        role="radio"
                        aria-checked={format === fmt.id}
                        className={cn('model-format-card', format === fmt.id && 'on')}
                        onClick={() => changeFormat(fmt.id)}
                      >
                        <div className="model-format-head">
                          <b>{fmt.name}</b>
                          {recommended ? <span className="model-rec-badge">推荐</span> : null}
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
            <span>已选模型配置（{draftRows.length}）</span>
            <small>费率未手动修改时默认按 0 保存且可直接被轮次选用</small>
          </div>

          <div className="model-acc-list">
            {draftRows.map((row) => {
              const expanded = expandedUid === row.uid || Boolean(editing);
              return (
                <div key={row.uid} className={cn('model-acc-row', row.testError && 'is-error')}>
                  <div className="model-acc-summary">
                    {!editing ? (
                      <button
                        type="button"
                        className="model-acc-expand"
                        aria-expanded={expanded}
                        aria-label="展开详细参数"
                        onClick={() => setExpandedUid(expanded ? null : row.uid)}
                      >
                        <ChevronRight size={14} className={cn(expanded && 'rotate-90')} />
                      </button>
                    ) : null}
                    <div className="min-w-0">
                      <Input
                        className="h-9"
                        aria-label="显示名称"
                        value={row.displayName}
                        onChange={(e) =>
                          updateRow(row.uid, { displayName: e.target.value, displayNameCustomized: true })
                        }
                      />
                      <div className="model-acc-id">{row.model}</div>
                    </div>
                    <select
                      className="select h-9"
                      aria-label="联网搜索路线"
                      value={row.searchRoute}
                      onChange={(e) => updateRow(row.uid, { searchRoute: e.target.value as SearchRoute })}
                    >
                      {routes.map((r) => (
                        <option key={r.id} value={r.id}>
                          {r.label}
                        </option>
                      ))}
                    </select>
                    <label className="model-acc-think">
                      <Switch.Root
                        className="switch"
                        checked={row.supportsThinking}
                        onCheckedChange={(v) => updateRow(row.uid, { supportsThinking: v })}
                      >
                        <Switch.Thumb className="switch-thumb" />
                      </Switch.Root>
                      <span>支持思考</span>
                    </label>
                    <span className="model-acc-meta">
                      {Math.round((Number(row.contextWindow) || 128000) / 1000)}k ·{' '}
                      {row.ratesMode === 'zero' ? '费率 0' : '自定义费率'}
                    </span>
                    {!editing && draftRows.length > 1 ? (
                      <button
                        type="button"
                        className="model-acc-del"
                        aria-label="移除该模型"
                        onClick={() => setDraftRows((rows) => rows.filter((x) => x.uid !== row.uid))}
                      >
                        <Trash2 size={14} />
                      </button>
                    ) : null}
                  </div>

                  {row.testError ? (
                    <div className="model-acc-error" role="alert">
                      <AlertCircle size={13} />
                      <span>{row.testError}</span>
                    </div>
                  ) : null}

                  {expanded ? (
                    <div className="model-acc-detail">
                      <div className="model-acc-detail-grid">
                        <div className="field">
                          <label>上下文窗口 (token)</label>
                          <Input
                            inputMode="numeric"
                            placeholder="128000"
                            className="h-9 font-mono"
                            value={row.contextWindow}
                            onChange={(e) => updateRow(row.uid, { contextWindow: e.target.value })}
                          />
                        </div>
                        <div className="field">
                          <label>最大输出 (token)</label>
                          <Input
                            inputMode="numeric"
                            placeholder="8192"
                            className="h-9 font-mono"
                            value={row.maxOutput}
                            onChange={(e) => updateRow(row.uid, { maxOutput: e.target.value })}
                          />
                        </div>
                      </div>
                      <div className="model-rates-head">
                        <span>费率（积分，前四项每百万 token，搜索每次；留空默认按 0 保存）</span>
                        <div className="flex gap-3">
                          {row.officialRates ? (
                            <button
                              type="button"
                              className="model-link-btn"
                              onClick={() => applyOfficialRates(row.uid)}
                            >
                              填入官方参考费率
                            </button>
                          ) : null}
                          {row.ratesMode !== 'zero' ? (
                            <button
                              type="button"
                              className="model-link-btn"
                              onClick={() => resetZeroRates(row.uid)}
                            >
                              重置为 0
                            </button>
                          ) : null}
                        </div>
                      </div>
                      <div className="rate-grid">
                        {RATE_FIELDS.map(([k, label]) => (
                          <label key={k}>
                            <span>{label}</span>
                            <Input
                              inputMode="decimal"
                              className="h-9 font-mono"
                              placeholder={row.officialRates ? `参考 ${row.officialRates[k]}` : '0'}
                              value={row.rates[k]}
                              onChange={(e) => updateRate(row.uid, k, e.target.value)}
                            />
                          </label>
                        ))}
                      </div>
                    </div>
                  ) : null}
                </div>
              );
            })}
          </div>

          {err ? <ErrorBox message={err.message} problems={err.problems} /> : null}

          <div className="head-actions mt-4">
            <Button type="button" onClick={onClose} disabled={busy}>
              取消
            </Button>
            <Button
              type="submit"
              variant="default"
              disabled={busy || !draftRows.length || !baseUrl.trim() || draftRows.some((r) => !r.model.trim() || !r.displayName.trim())}
            >
              {busy
                ? '测试中…'
                : editing
                  ? '测试并保存'
                  : `并发测试并添加 (${draftRows.length})`}
            </Button>
          </div>
        </form>
      )}
    </Dialog>
  );
}

// TavilyKey is the site's Tavily key, which models without a search
// service of their own search with. Saving it runs one real search.
function TavilyKey({ state, masterKey, onSaved }: { state: { set: boolean; keyLast4: string }; masterKey: boolean; onSaved: (s: State) => void }) {
  const [key, setKey] = useState('');
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState('');

  async function run(method: 'PUT' | 'DELETE') {
    setBusy(true);
    setErr('');
    try {
      onSaved(await api<State>(method, '/api/admin/tavily', method === 'PUT' ? { key } : undefined));
      setKey('');
      toast.success(method === 'PUT' ? '已保存 Tavily key' : '已删除 Tavily key');
    } catch (ex) {
      setErr(ex instanceof ApiError ? ex.message : '保存失败');
    } finally {
      setBusy(false);
    }
  }

  return (
    <form className="tavily-key" onSubmit={(e) => { e.preventDefault(); void run('PUT'); }}>
      <div className="field">
        <label htmlFor="tk">站点 Tavily key</label>
        <div className="flex flex-wrap gap-2">
          <Input
            id="tk"
            type="password"
            autoComplete="off"
            className="min-w-0 flex-1"
            disabled={!masterKey || busy}
            value={key}
            onChange={(e) => setKey(e.target.value)}
            placeholder={!masterKey ? '不能保存 key' : state.set ? `已保存 ····${state.keyLast4}, 填新的替换` : 'tvly-…'}
          />
          <Button type="submit" size="sm" variant="default" disabled={busy || !key.trim()}>
            {busy ? '测试中…' : '测试并保存'}
          </Button>
          {state.set ? (
            <Button type="button" size="sm" variant="ghost" disabled={busy} onClick={() => void run('DELETE')}>
              删除
            </Button>
          ) : null}
        </div>
        <span className="hint">没有自带搜索的模型用它搜索（只搜索，不抓取网页）。保存前会做一次真实搜索。</span>
      </div>
      {err ? <ErrorBox message={err} /> : null}
    </form>
  );
}
