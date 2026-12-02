// A paper's difficulty assessment (#289): the AI's 1–5 scores of how hard
// it is to read, overall and along five dimensions.
import { credits } from '@/lib/credits';
import { day } from '@/lib/papers';

export interface Score { score: number; reason: string }

export interface Assessment {
  overall: number;
  scores: Record<string, Score>;
  // what it read: the abstract (a preliminary assessment) or the text
  basis: 'abstract' | 'text';
  // the reader's own, from their personal copy
  mine: boolean;
  // the reader's own, of a copy since fetched anew
  stale: boolean;
  createdAt: string;
}

// AssessmentView is a card's assessment, and what assessing the reader's
// personal copy is expected to cost (null when they cannot).
export interface AssessmentView {
  current: Assessment | null;
  estimate: { credits: number; own: boolean } | null;
}

// DIMENSIONS are the dimensions an assessment scores, in the card's order.
export const DIMENSIONS: [key: string, label: string][] = [
  ['math', '数学深度'],
  ['prerequisites', '前置知识'],
  ['abstraction', '概念抽象度'],
  ['experiments', '实验与工程'],
  ['length', '篇幅与密度'],
];

// basisText says what the assessment read, and when.
export function basisText(a: Assessment): string {
  const basis = a.basis === 'abstract' ? '据摘要' : a.mine ? '据正文（仅你可见）' : '据正文';
  return `${basis} · ${day(a.createdAt)}`;
}

// assessText is what the button to assess the reader's copy says beside
// it.
export function assessText(e: { credits: number; own: boolean }): string {
  return e.own ? '用你的自带模型评估，不扣积分' : `预计 ${credits(e.credits)} 积分`;
}

// assessLabel is the button's label: to assess, or to assess again.
export function assessLabel(a: Assessment | null): string {
  return a?.mine ? '重新评估' : '用正文评估';
}
