// A provider configuration (ADR 0008, ADR 0020) as the admin page and
// reader own-model page offer it: choosing one fills in its address,
// recommended protocol, display name, and per-model official defaults.

import type { ApiError, BatchModelFailure, Problem } from '@/lib/api';

export interface FetchedUpstreamModel {
  id: string;
  defaults?: Partial<ModelDefault> | null;
}

export function apiProblems(ex: ApiError): Problem[] {
  return ex.problems.map((p) => (typeof p === 'string' ? { message: p } : p));
}

export function supportsNativeWebSearch(format: string): boolean {
  return format === 'anthropic' || format === 'openai_responses';
}

export function effectiveProvider(provider: string, format: string, presets: Preset[]): string {
  if (!provider) return '';
  const preset = presets.find((p) => p.id === provider);
  return preset && allowsFormat(preset, format) ? provider : '';
}

export function presetModelsToFetched(preset: Preset | undefined): FetchedUpstreamModel[] {
  return preset?.models?.length ? preset.models.map((m) => ({ id: m.model, defaults: m })) : [];
}

export function buildModelComboboxOptions(
  fetched: FetchedUpstreamModel[],
  presets: Preset[],
  providerId: string,
): { id: string; matched: boolean; defaults?: Partial<ModelDefault> | null }[] {
  const seen = new Set<string>();
  const out: { id: string; matched: boolean; defaults?: Partial<ModelDefault> | null }[] = [];
  for (const item of fetched) {
    if (!item.id || seen.has(item.id)) continue;
    seen.add(item.id);
    const matched = Boolean(item.defaults || lookupModelDefault(presets, providerId, item.id));
    out.push({ id: item.id, matched, defaults: item.defaults });
  }
  return out;
}

// resolveFormatBaseUrl updates a blank or known-default address when switching
// upstream protocol while keeping any custom/relay URL typed by the user.
export function resolveFormatBaseUrl(
  currentBaseUrl: string,
  providerId: string,
  nextFormat: string,
  formats: Format[],
  presets: Preset[],
): string {
  const defaults = [...formats.map((x) => x.baseUrl), ...presets.map((p) => p.baseUrl)].filter(Boolean);
  const cur = currentBaseUrl.trim();
  if (cur && !defaults.includes(cur)) return currentBaseUrl;
  const preset = presets.find((p) => p.id === providerId);
  if (preset && allowsFormat(preset, nextFormat)) return preset.baseUrl;
  return formats.find((x) => x.id === nextFormat)?.baseUrl ?? '';
}

export interface Rates {
  input: number;
  cacheRead: number;
  cacheWrite: number;
  output: number;
  search: number;
}

export interface ModelDefault {
  model: string;
  contextWindow: number;
  maxOutput: number;
  searchRoute: SearchRoute;
  supportsThinking: boolean;
  rates: Rates;
}

export interface Preset {
  id: string;
  name: string;
  format: string;
  allowedFormats?: string[];
  baseUrl: string;
  displayName: string;
  defaultSearchRoute?: SearchRoute;
  models?: ModelDefault[];
}

interface Fields { provider: string; baseUrl: string; displayName: string }

// chooseProvider switches the form to another provider (or none): a field
// still blank, or still holding the old provider's default, takes the new
// one's; what the admin typed stays.
export function chooseProvider<F extends Fields>(f: F, next: string, presets: Preset[]): F {
  const before = presets.find((p) => p.id === f.provider);
  const after = presets.find((p) => p.id === next);
  const pick = (value: string, key: 'baseUrl' | 'displayName') => (value === '' || value === before?.[key] ? after?.[key] ?? '' : value);
  return { ...f, provider: next, baseUrl: pick(f.baseUrl, 'baseUrl'), displayName: pick(f.displayName, 'displayName') };
}

// An interface format as the admin page offers it, with its default
// address ('' when it has none).
export interface Format { id: string; name: string; baseUrl: string }

export const FORMAT_DESCS: Record<string, string> = {
  openai: '经典 /chat/completions 兼容协议，绝大多数国产与中转服务支持。',
  openai_responses: 'OpenAI 官方推荐协议，支持原生 web_search 与推理摘要回传。',
  anthropic: 'Anthropic 官方协议，支持原生 web_search / web_fetch 与 thinking。',
};

export const PROVIDER_TAGS: Record<string, string> = {
  deepseek: '内置 DeepSeek 搜索 · 支持思考',
  openai: 'Responses API 原生联网与推理',
  anthropic: 'Claude 原生搜索抓取 · Thinking',
  gemini: 'Google OpenAI 兼容 · 长上下文',
  glm: '智谱开放平台 · 混合推理',
  kimi: '月之暗面 Moonshot · 长上下文',
  minimax: 'MiniMax M2 系列 · 思维链兼容',
  qwen: '阿里云百炼 · Qwen3 系列',
};

// chooseFormat switches the form to another interface format: an address
// still blank or still holding a default (of a format or a provider) takes
// the new format's, a provider of another format is dropped, and so is a
// search route the format does not offer.
export function chooseFormat<F extends Fields & { format: string; searchRoute: SearchRoute }>(f: F, next: string, formats: Format[], presets: Preset[]): F {
  const defaults = [...formats.map((x) => x.baseUrl), ...presets.map((p) => p.baseUrl)];
  const provider = presets.some((p) => p.id === f.provider && allowsFormat(p, next)) ? f.provider : '';
  const baseUrl = f.baseUrl === '' || defaults.includes(f.baseUrl) ? formats.find((x) => x.id === next)?.baseUrl ?? '' : f.baseUrl;
  return { ...f, format: next, provider, baseUrl, searchRoute: keepRoute(f.searchRoute, next, provider) };
}

// allowsFormat checks whether a preset supports the given upstream format.
export function allowsFormat(preset: Preset | undefined, format: string): boolean {
  if (!preset) return false;
  return preset.format === format || Boolean(preset.allowedFormats?.includes(format));
}

// How a model's runs reach the web (ADR 0008, ADR 0020): left to resolve
// (an Anthropic / OpenAI Responses model searches with the provider's own
// tools, a DeepSeek model with DeepSeek, any other with the site's Tavily
// key), a route named, or no web at all.
export type SearchRoute = '' | 'provider' | 'tavily' | 'deepseek' | 'off';

const routeNames: Record<Exclude<SearchRoute, ''>, string> = {
  provider: '服务商自带搜索和抓取', deepseek: 'DeepSeek 搜索和抓取', tavily: 'Tavily 搜索', off: '不联网',
};

// searchRoutes are the routes a model of the format and provider can take,
// first the one that resolves.
export function searchRoutes(format: string, provider: string): { id: SearchRoute; label: string }[] {
  const own = supportsNativeWebSearch(format);
  const ds = provider === 'deepseek';
  const auto = own ? routeNames.provider : ds ? routeNames.deepseek : 'Tavily, 需要站点的 Tavily key';
  return [
    { id: '', label: `自动（${auto}）` },
    ...(own ? [{ id: 'provider' as const, label: routeNames.provider }] : []),
    ...(ds ? [{ id: 'deepseek' as const, label: routeNames.deepseek }] : []),
    { id: 'tavily', label: `${routeNames.tavily}（站点的 Tavily key）` },
    { id: 'off', label: routeNames.off },
  ];
}

// keepRoute is the route a form keeps when its format or provider changes.
export const keepRoute = (route: SearchRoute, format: string, provider: string): SearchRoute =>
  searchRoutes(format, provider).some((r) => r.id === route) ? route : '';

// routeChoice is the route an admin chose for a model, by name.
export const routeChoice = (r: SearchRoute) => (r === '' ? '自动' : routeNames[r]);

// searchLabel is what a model searches with now, as the server resolved it.
export const searchLabel = (m: { search: SearchRoute; searchReady: boolean }) =>
  !m.searchReady || m.search === '' ? '没有搜索路线' : routeNames[m.search];

// lookupModelDefault finds official metadata for modelId within provider
// (or across all presets when providerId is ''), preferring exact match then
// longest dated/variant prefix separated by '-' or ':'.
export function lookupModelDefault(presets: Preset[], providerId: string, modelId: string): ModelDefault | null {
  const clean = modelId.trim().toLowerCase();
  if (!clean) return null;
  const candidates = providerId
    ? (presets.find((p) => p.id === providerId)?.models ?? [])
    : presets.flatMap((p) => p.models ?? []);
  const exact = candidates.find((c) => c.model.toLowerCase() === clean);
  if (exact) return exact;
  let best: ModelDefault | null = null;
  let bestLen = 0;
  for (const c of candidates) {
    const base = c.model.toLowerCase();
    if ((clean.startsWith(`${base}-`) || clean.startsWith(`${base}:`)) && base.length > bestLen) {
      best = c;
      bestLen = base.length;
    }
  }
  return best;
}

export function defaultModelDisplayName(providerName: string, modelId: string): string {
  const p = providerName.trim();
  const m = modelId.trim();
  if (!p) return m;
  if (!m) return p;
  return `${p}/${m}`;
}

// extractProviderPrefix recovers the provider label from a saved model's
// displayName ("Provider/model") so edit mode starts with the same clean
// provider prefix + optional alias split as add mode.
export function extractProviderPrefix(displayName: string, modelId: string, fallback: string): string {
  const name = displayName.trim();
  const model = modelId.trim();
  if (model && name.endsWith(`/${model}`)) {
    return name.slice(0, -(model.length + 1)).trim();
  }
  if (fallback.trim()) return fallback.trim();
  const slash = name.indexOf('/');
  return slash > 0 ? name.slice(0, slash).trim() : '';
}

export type RateKey = keyof Rates;
export const RATE_KEYS: RateKey[] = ['input', 'cacheRead', 'cacheWrite', 'output', 'search'];

export interface ModelDraftRow {
  uid: string;
  model: string;
  displayName: string;
  displayNameCustomized: boolean;
  contextWindow: string;
  maxOutput: string;
  searchRoute: SearchRoute;
  supportsThinking: boolean;
  rates: Record<RateKey, string>;
  officialRates: Rates | null;
  ratesMode: 'zero' | 'official' | 'custom';
  testError?: string;
}

const EMPTY_RATES: Record<RateKey, string> = { input: '', cacheRead: '', cacheWrite: '', output: '', search: '' };

export function createModelDraftRow(
  providerName: string,
  providerId: string,
  modelId: string,
  presets: Preset[],
  fetchedDefault?: Partial<ModelDefault> | null,
): ModelDraftRow {
  const preset = presets.find((p) => p.id === providerId);
  const catalog = lookupModelDefault(presets, providerId, modelId);
  const merged = fetchedDefault ?? catalog;
  const searchRoute = (merged?.searchRoute ?? preset?.defaultSearchRoute ?? '') as SearchRoute;
  const cleanModel = modelId.trim();
  return {
    uid: `${cleanModel || 'row'}-${Math.random().toString(36).slice(2, 8)}`,
    model: cleanModel,
    displayName: cleanModel ? defaultModelDisplayName(providerName || preset?.displayName || '', cleanModel) : '',
    displayNameCustomized: false,
    contextWindow: String(merged?.contextWindow ?? 128000),
    maxOutput: String(merged?.maxOutput ?? 8192),
    searchRoute,
    supportsThinking: merged?.supportsThinking ?? false,
    rates: { ...EMPTY_RATES },
    officialRates: merged?.rates ?? null,
    ratesMode: 'zero',
  };
}

// selectDraftRowModel applies a picked model (from preset or upstream fetch) to
// an existing draft row: syncing its default displayName unless a custom alias
// was set, filling official context/output/capability defaults, and updating
// reference rates without discarding manually edited custom rates.
export function selectDraftRowModel(
  row: ModelDraftRow,
  modelId: string,
  providerName: string,
  providerId: string,
  format: string,
  presets: Preset[],
  fetchedDefault?: Partial<ModelDefault> | null,
): ModelDraftRow {
  const clean = modelId.trim();
  const effectiveProviderId = effectiveProvider(providerId, format, presets);
  const catalog = lookupModelDefault(presets, providerId, clean);
  const merged = fetchedDefault ?? catalog;
  const nextOfficial = merged?.rates ?? null;
  const nextDisplayName = row.displayNameCustomized
    ? row.displayName
    : defaultModelDisplayName(providerName, clean);

  let nextRates = row.rates;
  let nextRatesMode = row.ratesMode;
  if (row.ratesMode === 'official') {
    if (nextOfficial) {
      nextRates = {
        input: String(nextOfficial.input),
        cacheRead: String(nextOfficial.cacheRead),
        cacheWrite: String(nextOfficial.cacheWrite),
        output: String(nextOfficial.output),
        search: String(nextOfficial.search),
      };
    } else {
      nextRates = { ...EMPTY_RATES };
      nextRatesMode = 'zero';
    }
  }

  return {
    ...row,
    model: clean,
    displayName: nextDisplayName,
    contextWindow: merged?.contextWindow ? String(merged.contextWindow) : (row.contextWindow || '128000'),
    maxOutput: merged?.maxOutput ? String(merged.maxOutput) : (row.maxOutput || '8192'),
    searchRoute: merged?.searchRoute !== undefined
      ? keepRoute(merged.searchRoute, format, effectiveProviderId)
      : keepRoute(row.searchRoute, format, effectiveProviderId),
    supportsThinking: merged?.supportsThinking ?? row.supportsThinking,
    officialRates: nextOfficial,
    rates: nextRates,
    ratesMode: nextRatesMode,
    testError: undefined,
  };
}

function parseNonNegOrZero(raw: string): number {
  const trimmed = raw.trim();
  if (!trimmed) return 0;
  const n = Number(trimmed);
  return Number.isFinite(n) && n >= 0 ? n : 0;
}

export function draftRowToPayload(
  base: { format: string; provider: string; baseUrl: string; key: string },
  row: ModelDraftRow,
  presets: Preset[],
) {
  const provider = effectiveProvider(base.provider, base.format, presets);
  const cw = row.contextWindow.trim();
  const mo = row.maxOutput.trim();
  const rates: Rates = {
    input: parseNonNegOrZero(row.rates.input),
    cacheRead: parseNonNegOrZero(row.rates.cacheRead),
    cacheWrite: parseNonNegOrZero(row.rates.cacheWrite),
    output: parseNonNegOrZero(row.rates.output),
    search: parseNonNegOrZero(row.rates.search),
  };
  const cleanModel = row.model.trim();
  return {
    format: base.format,
    provider,
    baseUrl: base.baseUrl.trim(),
    key: base.key,
    model: cleanModel,
    displayName: row.displayName.trim() || cleanModel,
    contextWindow: cw === '' ? null : Number(cw),
    maxOutput: mo === '' ? null : Number(mo),
    searchRoute: keepRoute(row.searchRoute, base.format, provider),
    supportsThinking: row.supportsThinking,
    rates,
  };
}

export function mapBatchFailures(rows: ModelDraftRow[], failures: BatchModelFailure[]): ModelDraftRow[] {
  const byIndex = new Map<number, string>();
  for (const f of failures) byIndex.set(f.index, f.message || '测试连接没通过');
  return rows.map((r, i) => ({ ...r, testError: byIndex.get(i) }));
}
