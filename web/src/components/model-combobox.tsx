import { useEffect, useMemo, useRef, useState } from 'react';
import { Popover } from 'radix-ui';
import { Check, ChevronDown } from 'lucide-react';
import { defaultModelDisplayName, type ModelDefault } from '@/lib/provider';
import { cn } from '@/lib/utils';

export interface ModelComboboxOption {
  id: string;
  matched: boolean;
  defaults?: Partial<ModelDefault> | null;
}

// ModelCombobox combines free-text model ID input with a searchable dropdown
// of fetched/preset models labeled as "供应商/模型名称". Rendering the dropdown
// via Radix Popover anchored inside the dialog portal prevents scroll clipping
// and ensures opening/closing never resizes the modal or shifts form rows.
export function ModelCombobox({
  value,
  providerName,
  options,
  usedModels,
  fetchedFromRemote,
  portalContainer,
  open: controlledOpen,
  onOpenChange: controlledOnOpenChange,
  onChange,
  onSelect,
  placeholder = '输入或选择模型 ID',
  ariaLabel = '模型名称',
}: {
  value: string;
  providerName: string;
  options: ModelComboboxOption[];
  usedModels?: Set<string>;
  fetchedFromRemote?: boolean;
  portalContainer: HTMLElement | null;
  open?: boolean;
  onOpenChange?: (open: boolean) => void;
  onChange: (value: string) => void;
  onSelect: (option: ModelComboboxOption) => void;
  placeholder?: string;
  ariaLabel?: string;
}) {
  const [innerOpen, setInnerOpen] = useState(false);
  const open = controlledOpen !== undefined ? controlledOpen : innerOpen;
  const setOpen = (next: boolean) => {
    if (controlledOnOpenChange) controlledOnOpenChange(next);
    else setInnerOpen(next);
  };

  // Show all options when opened via focus/click; filter only once the user types.
  const [filtering, setFiltering] = useState(false);
  const [activeIndex, setActiveIndex] = useState(0);
  const inputRef = useRef<HTMLInputElement>(null);
  const listRef = useRef<HTMLDivElement>(null);

  const prefix = providerName.trim();

  const visible = useMemo(() => {
    const q = filtering ? value.trim().toLowerCase() : '';
    if (!q) return options;
    return options.filter((opt) => {
      const full = defaultModelDisplayName(prefix, opt.id).toLowerCase();
      return opt.id.toLowerCase().includes(q) || full.includes(q);
    });
  }, [options, filtering, value, prefix]);

  useEffect(() => {
    if (!open) {
      setFiltering(false);
      return;
    }
    const idx = visible.findIndex((o) => o.id === value);
    setActiveIndex(idx >= 0 ? idx : 0);
  }, [open, visible, value]);

  useEffect(() => {
    if (!open || !listRef.current) return;
    const el = listRef.current.children[activeIndex] as HTMLElement | undefined;
    el?.scrollIntoView({ block: 'nearest' });
  }, [activeIndex, open]);

  function pick(opt: ModelComboboxOption) {
    onSelect(opt);
    setFiltering(false);
    setOpen(false);
  }

  return (
    <Popover.Root open={open} onOpenChange={setOpen}>
      <Popover.Anchor asChild>
        <div className={cn('model-combo', open && 'is-open')}>
          {prefix ? (
            <span
              className="model-combo-prefix"
              title={prefix}
              onMouseDown={(e) => {
                e.preventDefault();
                inputRef.current?.focus();
                setFiltering(false);
                setOpen(true);
              }}
            >
              {prefix}
              <span aria-hidden="true">/</span>
            </span>
          ) : null}
          <input
            ref={inputRef}
            type="text"
            role="combobox"
            aria-label={ariaLabel}
            aria-expanded={open}
            aria-autocomplete="list"
            autoComplete="off"
            spellCheck={false}
            className="model-combo-input"
            value={value}
            placeholder={placeholder}
            onFocus={() => {
              setFiltering(false);
              setOpen(true);
            }}
            onClick={() => {
              if (!open) {
                setFiltering(false);
                setOpen(true);
              }
            }}
            onChange={(e) => {
              onChange(e.target.value);
              setFiltering(true);
              if (!open) setOpen(true);
            }}
            onKeyDown={(e) => {
              if (e.key === 'ArrowDown') {
                e.preventDefault();
                if (!open) {
                  setFiltering(false);
                  setOpen(true);
                } else if (visible.length) {
                  setActiveIndex((i) => (i + 1) % visible.length);
                }
              } else if (e.key === 'ArrowUp') {
                e.preventDefault();
                if (open && visible.length) {
                  setActiveIndex((i) => (i - 1 + visible.length) % visible.length);
                }
              } else if (e.key === 'Enter' && open) {
                if (visible[activeIndex]) {
                  e.preventDefault();
                  pick(visible[activeIndex]);
                } else {
                  setOpen(false);
                }
              } else if (e.key === 'Escape' && open) {
                e.preventDefault();
                e.stopPropagation();
                setOpen(false);
              }
            }}
          />
          <button
            type="button"
            tabIndex={-1}
            className="model-combo-toggle"
            aria-label={open ? '收起模型列表' : '展开模型列表'}
            onMouseDown={(e) => {
              // Prevent blurring input before toggling dropdown.
              e.preventDefault();
            }}
            onClick={() => {
              const next = !open;
              setFiltering(false);
              setOpen(next);
              if (next) inputRef.current?.focus();
            }}
          >
            <ChevronDown size={14} className={cn('model-combo-chev', open && 'open')} />
          </button>
        </div>
      </Popover.Anchor>

      <Popover.Portal container={portalContainer}>
        <Popover.Content
          side="bottom"
          align="start"
          sideOffset={4}
          collisionPadding={12}
          className="model-combo-popover"
          onOpenAutoFocus={(e) => e.preventDefault()}
          onCloseAutoFocus={(e) => e.preventDefault()}
          onInteractOutside={(e) => {
            if (inputRef.current && inputRef.current.closest('.model-combo')?.contains(e.target as Node)) {
              e.preventDefault();
            }
          }}
        >
          <div className="model-combo-head">
            <span>
              {options.length
                ? fetchedFromRemote
                  ? `已拉取 ${options.length} 个模型`
                  : `内置 ${options.length} 个预设`
                : '暂无候选项'}
            </span>
            <small>{fetchedFromRemote ? '输入可筛选或自定义' : '点「拉取模型」获取实时列表'}</small>
          </div>

          {visible.length ? (
            <div ref={listRef} className="model-combo-list" role="listbox" aria-label="候选模型">
              {visible.map((opt, idx) => {
                const selected = opt.id === value;
                const usedElsewhere = !selected && Boolean(usedModels?.has(opt.id));
                const fullName = defaultModelDisplayName(prefix, opt.id);
                return (
                  <button
                    key={opt.id}
                    type="button"
                    role="option"
                    aria-selected={selected}
                    className={cn(
                      'model-combo-item',
                      idx === activeIndex && 'is-active',
                      selected && 'is-selected',
                    )}
                    onMouseEnter={() => setActiveIndex(idx)}
                    onMouseDown={(e) => e.preventDefault()}
                    onClick={() => pick(opt)}
                  >
                    <span className="model-combo-check" aria-hidden="true">
                      {selected ? <Check size={13} /> : null}
                    </span>
                    <span className="model-combo-label" title={fullName}>
                      {prefix ? (
                        <>
                          <span className="model-combo-label-prefix">{prefix}/</span>
                          <span>{opt.id}</span>
                        </>
                      ) : (
                        opt.id
                      )}
                    </span>
                    <span className="model-combo-badges">
                      {usedElsewhere ? <span className="model-combo-badge used">已在列表</span> : null}
                      {opt.matched ? <span className="model-combo-badge">官方参数</span> : null}
                    </span>
                  </button>
                );
              })}
            </div>
          ) : (
            <div className="model-combo-empty">
              {value.trim()
                ? `未匹配到候选项，可直接使用自定义模型「${defaultModelDisplayName(prefix, value.trim())}」`
                : '可直接输入模型 ID，或点击上方「拉取模型」获取上游列表'}
            </div>
          )}
        </Popover.Content>
      </Popover.Portal>
    </Popover.Root>
  );
}
