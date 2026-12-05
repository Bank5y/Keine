import { credits } from '@/lib/credits';

// A paper's full translation (#255), as the card shows it: where the
// reader's translation stands, its progress by section, and before it
// starts what it is expected to cost.

export type TranslationState = 'none' | 'queued' | 'running' | 'paused' | 'done';

export interface SectionProgress { id: string; title: string; total: number; done: number; failed: number }
export interface FailedUnit { id: string; section: string; error: string }

export interface Translation {
  state: TranslationState;
  // why it is paused: the requester's credits ran out, or no model
  paused?: 'credits' | 'model';
  // the translation is (would be) the reader's own, not shared
  personal: boolean;
  // the reader started it, and so may continue it
  requester: boolean;
  // who started it, which a shared translation is signed with
  requestedBy?: string;
  total: number;
  done: number;
  failed: number;
  // units kept as one whole: their sentences could not be aligned
  whole: number;
  // units translated with an older version of the prompt, which the
  // reader may have translated again
  outdated: number;
  sections: SectionProgress[];
  failedUnits: FailedUnit[];
}

// Estimate is what translating the paper is expected to cost; own/api:
// the reader's own model or external translation API translates it, at no credits.
export interface Estimate { credits: number; own: boolean; api?: boolean; provider?: string }

export interface TranslationView { translation: Translation; estimate: Estimate | null }

// updatable tells whether the translation is through with units
// translated the older way, which 更新译文 translates again.
export const updatable = (t: Translation) => t.state === 'done' && t.outdated > 0;

// translating tells whether the translation is under way, so the card
// keeps asking.
export const translating = (t: Translation) => t.state === 'queued' || t.state === 'running';

// progress is how much of it is through (translated or failed), 0 to 1.
export const progress = (t: { total: number; done: number; failed: number }) => (t.total ? (t.done + t.failed) / t.total : 0);

// estimateText says what starting it costs.
export function estimateText(e: Estimate): string {
  if (e.api) return `用外接翻译 API（${e.provider || '已选服务商'}）翻译，不扣积分`;
  if (e.own) return '用你的自带模型翻译，不扣积分';
  return `预计 ${credits(e.credits)} 积分`;
}

// FAILURES says why a unit could not be translated.
const FAILURES: Record<string, string> = {
  misaligned: '译文和原文的句子对不上',
  credits_insufficient: '重试的人积分不够',
  translation_unavailable: '没有可用的翻译模型',
  context_too_long: '这一段太长',
  api_no_key: '还没有填写外接翻译 API 的 key，请在「我的」页面配置后重试',
  api_invalid_key: '外接翻译 API 的 key 无效，请检查设置后重试',
  api_quota: '外接翻译 API 额度已用完，请检查账户额度后重试',
  api_error: '外接翻译 API 请求出错，请稍后重试',
};
export const failureText = (code: string) => FAILURES[code] ?? '模型出错';

// translationProgressText formats the compact reader dock status line for an
// in-flight, paused, or partially failed translation.
export function translationProgressText(t: Translation): string {
  if (t.state === 'paused') return `翻译已暂停 ${t.done}/${t.total}`;
  if (t.state === 'done') {
    const apiFailed = t.failedUnits.some((u) => u.error.startsWith('api_'));
    return apiFailed ? `${t.failed} 段未能翻译（请检查 key 或额度）` : `${t.failed} 段未能翻译`;
  }
  return `翻译中 ${t.done}/${t.total}`;
}

// statusText is the card's line for a translation under way, paused or
// done.
export function statusText(t: Translation): string {
  const of = `${t.done} / ${t.total} 段`;
  switch (t.state) {
    case 'queued': return `等待翻译 · ${of}`;
    case 'running': return `正在翻译 · ${of}`;
    case 'paused':
      if (t.paused === 'model') return `翻译已暂停：没有可用的翻译模型 · ${of}`;
      return `翻译已暂停：发起人今天的积分用完了 · ${of}`;
    case 'done': {
      const parts = [`全文译文已就绪 · 共 ${t.total} 段`];
      if (t.whole) parts.push(`${t.whole} 段整段对齐`);
      if (t.failed) parts.push(`${t.failed} 段未能翻译`);
      return parts.join(' · ');
    }
  }
  return '';
}
