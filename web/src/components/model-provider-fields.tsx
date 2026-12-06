import { ArrowLeft, Check, ChevronDown, SlidersHorizontal } from 'lucide-react';
import { Button } from '@/components/ui/button';
import { ProviderIcon } from '@/components/provider-icons';
import { FORMAT_DESCS, PROVIDER_TAGS, type Format, type Preset } from '@/lib/provider';
import { cn } from '@/lib/utils';

// Shared graphical provider wizard building blocks used by both admin site
// models (#306) and reader own models (#307).

export function ProviderCardGrid({
  presets,
  formats,
  onPick,
}: {
  presets: Preset[];
  formats: Format[];
  onPick: (providerId: string) => void;
}) {
  return (
    <div className="provider-card-grid">
      {presets.map((p) => (
        <button key={p.id} type="button" className="provider-card" onClick={() => onPick(p.id)}>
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
      <button key="custom" type="button" className="provider-card" onClick={() => onPick('')}>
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
  );
}

export function SelectedProviderBar({
  providerId,
  preset,
  onChangeProvider,
}: {
  providerId: string;
  preset?: Preset;
  onChangeProvider: () => void;
}) {
  return (
    <div className="provider-selected-bar">
      <div className="provider-selected-info">
        <span className="provider-selected-icon">
          <ProviderIcon id={providerId || 'custom'} size={17} />
        </span>
        <div className="min-w-0">
          <strong>{preset?.name ?? '自定义'}</strong>
          <span>{PROVIDER_TAGS[providerId] ?? '自定义端点或中转服务'}</span>
        </div>
      </div>
      <Button size="sm" variant="ghost" type="button" onClick={onChangeProvider}>
        <ArrowLeft size={13} />
        更换服务商
      </Button>
    </div>
  );
}

export function FormatAdvancedSection({
  open,
  onToggle,
  format,
  formats,
  recommendedFormat,
  onSelectFormat,
}: {
  open: boolean;
  onToggle: () => void;
  format: string;
  formats: Format[];
  recommendedFormat?: string;
  onSelectFormat: (formatId: string) => void;
}) {
  return (
    <div className="model-adv">
      <button
        type="button"
        className="model-adv-toggle"
        aria-expanded={open}
        onClick={onToggle}
      >
        <SlidersHorizontal size={13} />
        <span>高级选项</span>
        <span className="model-adv-pill">{formats.find((f) => f.id === format)?.name ?? format}</span>
        <ChevronDown size={14} className={cn('model-adv-chev', open && 'open')} />
      </button>
      {open ? (
        <div className="model-adv-body">
          <div className="model-adv-desc">
            切换上游协议格式（对接中转站时可用其他协议覆盖默认配置）
          </div>
          <div className="model-format-grid" role="radiogroup" aria-label="上游协议格式">
            {formats.map((fmt) => {
              const recommended = fmt.id === recommendedFormat;
              const selected = format === fmt.id;
              return (
                <button
                  key={fmt.id}
                  type="button"
                  role="radio"
                  aria-checked={selected}
                  className={cn('model-format-card', selected && 'on')}
                  onClick={() => onSelectFormat(fmt.id)}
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
  );
}
