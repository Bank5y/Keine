// A reader's own model (ADR 0010, ADR 0020) as the account page configures it:
// shares the 8 official provider presets, 3 native protocol formats, upstream
// model fetch, and thinking capability flag with admin site models, keeping a
// single model per reader and hiding admin-only rate fields.

import {
  allowsFormat,
  defaultModelDisplayName,
  extractProviderPrefix,
  lookupModelDefault,
  type Format,
  type ModelDefault,
  type Preset,
  type SearchRoute,
} from '@/lib/provider';

export type OwnSearch = 'off' | 'provider' | 'tavily' | 'deepseek';

// OwnModel is the saved model as the server returns it: keys only by last four.
export interface OwnModel {
  format: string;
  provider: string;
  baseUrl: string;
  model: string;
  displayName: string;
  contextWindow: number;
  search: OwnSearch;
  supportsThinking: boolean;
  keyLast4: string;
  tavilyLast4: string;
  inUse: boolean;
}

// what /api/me says of own models
export interface OwnModelsState { enabled: boolean; inUse: boolean; offline: boolean }

export interface OwnModelOptions {
  providers: Preset[];
  formats: Format[];
}

export interface OwnForm {
  provider: string;
  providerName: string;
  format: string;
  baseUrl: string;
  key: string;
  model: string;
  // as typed; '' leaves the server's conservative 32000 default
  contextWindow: string;
  search: OwnSearch;
  supportsThinking: boolean;
  tavilyKey: string;
}

export const emptyOwn: OwnForm = {
  provider: '',
  providerName: '',
  format: 'openai',
  baseUrl: '',
  key: '',
  model: '',
  contextWindow: '',
  search: 'off',
  supportsThinking: false,
  tavilyKey: '',
};

const OWN_SEARCH_LABELS: Record<OwnSearch, string> = {
  off: '不联网',
  provider: '服务商自带搜索',
  deepseek: 'DeepSeek 搜索',
  tavily: 'Tavily 搜索',
};

export function ownSearchLabel(search: OwnSearch): string {
  return OWN_SEARCH_LABELS[search] ?? '不联网';
}

// effectiveOwnProvider drops a preset provider when the reader overrode the
// upstream format in advanced options to one that preset does not allow.
export function effectiveOwnProvider(provider: string, format: string, presets: Preset[]): string {
  if (!provider) return '';
  const preset = presets.find((p) => p.id === provider);
  return preset && allowsFormat(preset, format) ? provider : '';
}

// ownSearchChoices are the web search routes available to an own model of the
// given upstream format and provider, with no web first.
export function ownSearchChoices(format: string, provider: string): { id: OwnSearch; label: string }[] {
  const nativeWeb = format === 'anthropic' || format === 'openai_responses';
  return [
    { id: 'off', label: '不联网' },
    ...(nativeWeb ? [{ id: 'provider' as const, label: '服务商自带搜索（需要你的服务支持）' }] : []),
    ...(provider === 'deepseek' ? [{ id: 'deepseek' as const, label: 'DeepSeek 搜索（用同一个 key）' }] : []),
    { id: 'tavily', label: 'Tavily（填你自己的 key）' },
  ];
}

export function keepOwnSearch(search: OwnSearch, format: string, provider: string): OwnSearch {
  return ownSearchChoices(format, provider).some((c) => c.id === search) ? search : 'off';
}

function ownDefaultSearch(
  route: SearchRoute | undefined,
  format: string,
  provider: string,
  preserveTavily = false,
  currentSearch?: OwnSearch,
): OwnSearch {
  if (route === 'provider' && (format === 'anthropic' || format === 'openai_responses')) return 'provider';
  if (route === 'deepseek' && provider === 'deepseek') return 'deepseek';
  if (route === 'off') return 'off';
  // Site RouteAuto ('') resolves to site Tavily for site models; an own model
  // cannot use the site's Tavily key, so start offline unless the reader
  // explicitly selected their own Tavily key.
  if (preserveTavily && currentSearch === 'tavily') return 'tavily';
  return 'off';
}

// pickOwnProvider initializes an OwnForm for one of the 8 official presets or
// custom (''), prefilling official protocol, URL, first model, context window,
// default search route and thinking capability.
export function pickOwnProvider(providerId: string, presets: Preset[]): OwnForm {
  const preset = presets.find((p) => p.id === providerId);
  if (!preset) {
    return { ...emptyOwn, providerName: '自定义' };
  }
  const first = preset.models?.[0];
  return {
    provider: preset.id,
    providerName: preset.displayName,
    format: preset.format,
    baseUrl: preset.baseUrl,
    key: '',
    model: first?.model ?? '',
    contextWindow: first ? String(first.contextWindow) : '',
    search: ownDefaultSearch(first?.searchRoute ?? preset.defaultSearchRoute, preset.format, preset.id),
    supportsThinking: first?.supportsThinking ?? false,
    tavilyKey: '',
  };
}

// switchOwnFormat switches upstream protocol in advanced options: replaces a
// blank or known-default address with the new format/preset default while
// keeping custom relay URLs, and drops unsupported search routes to 'off'.
export function switchOwnFormat(f: OwnForm, nextFormat: string, formats: Format[], presets: Preset[]): OwnForm {
  const preset = presets.find((p) => p.id === f.provider);
  const effProvider = effectiveOwnProvider(f.provider, nextFormat, presets);
  const defaultUrls = [...formats.map((x) => x.baseUrl), ...presets.map((p) => p.baseUrl)].filter(Boolean);
  const cur = f.baseUrl.trim();
  const baseUrl =
    !cur || defaultUrls.includes(cur)
      ? (effProvider && preset ? preset.baseUrl : formats.find((x) => x.id === nextFormat)?.baseUrl ?? '')
      : f.baseUrl;
  return {
    ...f,
    format: nextFormat,
    baseUrl,
    search: keepOwnSearch(f.search, nextFormat, effProvider),
  };
}

// selectOwnModel applies a chosen model ID (from preset or upstream fetch),
// filling official context window, search route and supportsThinking defaults.
export function selectOwnModel(
  f: OwnForm,
  modelId: string,
  presets: Preset[],
  fetchedDefault?: Partial<ModelDefault> | null,
): OwnForm {
  const clean = modelId.trim();
  const effProvider = effectiveOwnProvider(f.provider, f.format, presets);
  const catalog = lookupModelDefault(presets, f.provider, clean);
  const merged = fetchedDefault ?? catalog;
  return {
    ...f,
    model: clean,
    contextWindow: merged?.contextWindow ? String(merged.contextWindow) : f.contextWindow,
    search:
      merged?.searchRoute !== undefined
        ? ownDefaultSearch(merged.searchRoute, f.format, effProvider, true, f.search)
        : keepOwnSearch(f.search, f.format, effProvider),
    supportsThinking: merged?.supportsThinking ?? f.supportsThinking,
  };
}

// ownForm restores a saved OwnModel back into the form with keys left blank.
export function ownForm(m: OwnModel, presets: Preset[]): OwnForm {
  const preset = presets.find((p) => p.id === m.provider);
  const fallbackName = preset?.displayName ?? (m.provider || '自定义');
  const providerName = extractProviderPrefix(m.displayName || '', m.model, fallbackName);
  return {
    provider: m.provider,
    providerName: providerName || fallbackName,
    format: m.format || 'openai',
    baseUrl: m.baseUrl,
    key: '',
    model: m.model,
    contextWindow: String(m.contextWindow),
    search: m.search,
    supportsThinking: Boolean(m.supportsThinking),
    tavilyKey: '',
  };
}

// ownBody builds the PUT /api/me/own-model payload; empty keys keep stored ones.
export function ownBody(f: OwnForm, presets: Preset[]) {
  const effProvider = effectiveOwnProvider(f.provider, f.format, presets);
  const n = Number.parseInt(f.contextWindow.trim(), 10);
  const cleanModel = f.model.trim();
  const search = keepOwnSearch(f.search, f.format, effProvider);
  return {
    format: f.format,
    provider: effProvider,
    baseUrl: f.baseUrl.trim(),
    key: f.key.trim(),
    model: cleanModel,
    displayName: defaultModelDisplayName(f.providerName, cleanModel),
    contextWindow: Number.isFinite(n) && n > 0 ? n : null,
    search,
    supportsThinking: f.supportsThinking,
    tavilyKey: search === 'tavily' ? f.tavilyKey.trim() : '',
  };
}

// ownFetchBody builds the POST /api/me/own-model/fetch payload.
export function ownFetchBody(f: OwnForm, presets: Preset[]) {
  return {
    format: f.format,
    provider: effectiveOwnProvider(f.provider, f.format, presets),
    baseUrl: f.baseUrl.trim(),
    key: f.key.trim(),
  };
}

// creditLine names the service that writes the answer, and says so when
// the reader's own model reaches no web.
export function creditLine(provider: string | undefined, own: OwnModelsState | undefined): string {
  return `AI 生成 · ${provider || '模型服务'}${own?.inUse && own.offline ? ' · 未联网' : ''}`;
}
