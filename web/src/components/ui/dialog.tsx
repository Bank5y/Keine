import type { ReactNode } from 'react';
import { Dialog as D } from 'radix-ui';
import { X } from 'lucide-react';

// Dialog is the one modal shape of the app: a paper card with a brand rule.
// wide="reader" fits a lesson as the reader shows it.
// wide="models" uses a fixed-height flex shell (header + scrolling body +
// pinned footer) so expanding sections never shifts the modal frame or moves
// controls under the pointer.
export function Dialog({
  open,
  onOpenChange,
  title,
  subtitle,
  children,
  wide,
  closeDisabled,
}: {
  open: boolean;
  onOpenChange: (v: boolean) => void;
  title: string;
  subtitle?: string;
  children: ReactNode;
  wide?: boolean | 'reader' | 'models';
  closeDisabled?: boolean;
}) {
  if (wide === 'models') {
    return (
      <D.Root open={open} onOpenChange={onOpenChange}>
        <D.Portal>
          <D.Overlay className="fixed inset-0 z-40 bg-black/35 backdrop-blur-[1px] data-[state=open]:animate-in data-[state=open]:fade-in-0" />
          <D.Content
            aria-describedby={undefined}
            className="modal modal-models fixed top-1/2 left-1/2 z-50 flex h-[min(796px,calc(100vh-44px))] w-[calc(100vw-32px)] max-w-[920px] -translate-x-1/2 -translate-y-1/2 flex-col rounded-[var(--radius-card)] border border-border bg-surface shadow-[0_1px_2px_rgb(0_0_0/.06),0_28px_64px_-24px_rgb(0_0_0/.35)] outline-none data-[state=open]:animate-in data-[state=open]:fade-in-0"
          >
            <div className="modal-models-head">
              <div className="min-w-0">
                <D.Title>{title}</D.Title>
                {subtitle ? <p className="modal-models-sub">{subtitle}</p> : null}
              </div>
              <D.Close asChild>
                <button
                  type="button"
                  className="modal-close-btn"
                  aria-label="关闭"
                  disabled={closeDisabled}
                >
                  <X size={16} />
                </button>
              </D.Close>
            </div>
            {children}
          </D.Content>
        </D.Portal>
      </D.Root>
    );
  }

  return (
    <D.Root open={open} onOpenChange={onOpenChange}>
      <D.Portal>
        <D.Overlay className="fixed inset-0 z-40 bg-black/30 data-[state=open]:animate-in data-[state=open]:fade-in-0" />
        <D.Content
          aria-describedby={undefined}
          className={'modal fixed top-1/2 left-1/2 z-50 max-h-[calc(100vh-40px)] w-[calc(100vw-32px)] -translate-x-1/2 -translate-y-1/2 overflow-auto rounded-[var(--radius-card)] border border-border bg-surface p-7 shadow-[0_1px_2px_rgb(0_0_0/.05),0_24px_56px_-24px_rgb(0_0_0/.3)] outline-none data-[state=open]:animate-in data-[state=open]:fade-in-0 ' + (wide === 'reader' ? 'max-w-[780px]' : wide ? 'max-w-[560px]' : 'max-w-[420px]')}
        >
          <D.Title>{title}</D.Title>
          {children}
        </D.Content>
      </D.Portal>
    </D.Root>
  );
}
