export type TranslationAPIProvider = 'deepl' | 'google' | 'microsoft' | 'youdao';
export type DeepLTier = 'free' | 'pro';

export interface TranslationAPISummary {
  provider?: TranslationAPIProvider;
  displayName?: string;
  configured: boolean;
}

export interface TranslationAPIProviderView {
  provider: TranslationAPIProvider;
  displayName: string;
  configured: boolean;
  keyLast4: string;
  secretLast4: string;
  deeplTier?: DeepLTier;
  region: string;
  updatedAt?: string;
}

export interface TranslationAPIState {
  masterKey: boolean;
  activeProvider: TranslationAPIProvider | '';
  providers: Record<TranslationAPIProvider, TranslationAPIProviderView>;
}

export interface TranslationAPIForm {
  provider: TranslationAPIProvider;
  key: string;
  secret: string;
  deeplTier: DeepLTier;
  region: string;
}

export const TRANSLATION_PROVIDERS: { id: TranslationAPIProvider; label: string }[] = [
  { id: 'deepl', label: 'DeepL' },
  { id: 'google', label: 'Google 翻译' },
  { id: 'microsoft', label: '微软 Translator' },
  { id: 'youdao', label: '有道智云' },
];

export function formForProvider(st: TranslationAPIState | null, provider: TranslationAPIProvider): TranslationAPIForm {
  const saved = st?.providers[provider];
  return {
    provider,
    key: '',
    secret: '',
    deeplTier: saved?.deeplTier === 'pro' ? 'pro' : 'free',
    region: saved?.region ?? '',
  };
}

export function canSaveAPIForm(st: TranslationAPIState | null, f: TranslationAPIForm): boolean {
  if (!st || !st.masterKey) return false;
  const saved = st.providers[f.provider];
  const hasKey = Boolean(f.key.trim()) || Boolean(saved?.configured);
  if (!hasKey) return false;
  if (f.provider === 'youdao') {
    return Boolean(f.secret.trim()) || Boolean(saved?.configured);
  }
  return true;
}

export function apiSaveBody(f: TranslationAPIForm) {
  const base: Record<string, string> = {
    provider: f.provider,
    key: f.key.trim(),
  };
  if (f.provider === 'deepl') {
    base.deeplTier = f.deeplTier;
  }
  if (f.provider === 'microsoft') {
    base.region = f.region.trim();
  }
  if (f.provider === 'youdao') {
    base.secret = f.secret.trim();
  }
  return base;
}

export function activeSummaryText(st: TranslationAPIState | null): string {
  if (!st || !st.activeProvider) return '尚未保存可用的外接翻译服务商';
  const cur = st.providers[st.activeProvider];
  if (!cur?.configured) return '尚未保存可用的外接翻译服务商';
  const parts: string[] = [];
  if (cur.provider === 'deepl') parts.push(cur.deeplTier === 'pro' ? 'Pro' : 'Free');
  if (cur.provider === 'microsoft' && cur.region) parts.push(`区域 ${cur.region}`);
  if (cur.keyLast4) parts.push(`末 4 位 ${cur.keyLast4}`);
  return `当前生效：${cur.displayName}${parts.length ? `（${parts.join(' · ')}）` : ''}`;
}
