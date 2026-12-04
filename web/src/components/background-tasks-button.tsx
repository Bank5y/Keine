import { useEffect, useState } from 'react';
import { AlertCircle, BellRing, CheckCircle2, CircleSlash, Loader2, Telescope } from 'lucide-react';
import { Popover } from 'radix-ui';
import { toast } from 'sonner';
import { Button } from '@/components/ui/button';
import {
  explorationRunHref,
  getNotificationPermission,
  isRunUnread,
  requestDesktopNotificationPermission,
  summarizeTasks,
  type DesktopNotificationPermission,
} from '@/lib/background-tasks';
import {
  acknowledgeAllRuns,
  openBackgroundRun,
  refreshBackgroundRuns,
  useBackgroundTasks,
} from '@/lib/background-tasks-store';
import type { DialogueRunSummary } from '@/lib/dialogue-runs';
import { timeAgo } from '@/lib/notifications';
import { cn } from '@/lib/utils';

function statusMeta(status: DialogueRunSummary['status']) {
  if (status === 'running') return { label: '生成中', cls: 'is-running', Icon: Loader2 };
  if (status === 'done') return { label: '已完成', cls: 'is-done', Icon: CheckCircle2 };
  if (status === 'stopped') return { label: '已停止', cls: 'is-stopped', Icon: CircleSlash };
  return { label: '未完成', cls: 'is-error', Icon: AlertCircle };
}

export function BackgroundTasksButton({ path }: { path: string }) {
  const state = useBackgroundTasks();
  const counts = summarizeTasks(state);
  const [open, setOpen] = useState(false);
  const [permission, setPermission] = useState<DesktopNotificationPermission>(() => getNotificationPermission());

  useEffect(() => { setOpen(false); }, [path]);
  useEffect(() => {
    if (!open) return;
    setPermission(getNotificationPermission());
    void refreshBackgroundRuns();
  }, [open]);

  const label = counts.running > 0
    ? `探索任务（${counts.running} 项进行中）`
    : counts.unread > 0
      ? `探索任务（${counts.unread} 项已完成未读）`
      : '探索任务';

  async function enableDesktopNotifications() {
    const next = await requestDesktopNotificationPermission();
    setPermission(next);
    if (next === 'granted') {
      toast.success('已开启桌面通知，切到其他标签页时也能收到探索完成提醒。');
    } else if (next === 'denied') {
      toast('浏览器已禁止桌面通知，仍将通过站内提示通知你。');
    }
  }

  return (
    <Popover.Root open={open} onOpenChange={setOpen}>
      <Popover.Trigger asChild>
        <Button
          variant="round"
          size="round"
          title={label}
          aria-label={label}
          className={cn('bell bg-tasks-btn', counts.running > 0 && 'is-running')}
          data-testid="bg-tasks-trigger"
        >
          <Telescope />
          {counts.running > 0 ? (
            <span className="bell-count bg-task-count" data-testid="bg-tasks-running">{counts.running}</span>
          ) : counts.unread > 0 ? (
            <span className="bg-task-dot" data-testid="bg-tasks-unread" aria-hidden="true" />
          ) : null}
        </Button>
      </Popover.Trigger>
      <Popover.Portal>
        <Popover.Content
          align="end"
          sideOffset={10}
          collisionPadding={12}
          className="notif-pop bg-tasks-pop z-30 data-[state=open]:animate-in data-[state=open]:fade-in-0"
        >
          <div className="notif-pop-head">
            <span>探索任务{counts.running > 0 ? ` (${counts.running})` : ''}</span>
            {counts.unread > 0 ? (
              <Button variant="text" size="bare" onClick={() => acknowledgeAllRuns()}>全部标为已读</Button>
            ) : null}
          </div>

          {permission === 'default' ? (
            <div className="bg-tasks-perm">
              <span>切走标签页时接收桌面提醒</span>
              <Button variant="outline" size="sm" onClick={() => void enableDesktopNotifications()}>
                <BellRing />开启桌面通知
              </Button>
            </div>
          ) : null}

          <div className="notif-pop-list">
            {state.runs.length === 0 ? (
              <div className="notif-none">当前没有进行中或近期完成的探索任务</div>
            ) : (
              state.runs.map((run) => {
                const { label: statusLabel, cls, Icon } = statusMeta(run.status);
                const unread = isRunUnread(state, run);
                const href = explorationRunHref(run);
                const detail = run.status === 'error'
                  ? (run.errorMessage || '生成过程中出现异常')
                  : run.question?.text || '探索对话';
                return (
                  <button
                    key={run.id}
                    type="button"
                    className={cn('bg-task-item', unread && 'unread')}
                    disabled={!href}
                    onClick={() => {
                      setOpen(false);
                      openBackgroundRun(run);
                    }}
                  >
                    <span className="notif-dot" aria-hidden="true" />
                    <span className="bg-task-body">
                      <span className="bg-task-top">
                        <span className="bg-task-title">{run.explorationTitle || '探索对话'}</span>
                        <span className={cn('bg-task-status', cls)}>
                          <Icon className={cn(run.status === 'running' && 'spin')} aria-hidden="true" />
                          {statusLabel}
                        </span>
                      </span>
                      <span className="bg-task-detail">{detail}</span>
                      <span className="notif-time">{timeAgo(run.finishedAt ?? run.startedAt)}</span>
                    </span>
                  </button>
                );
              })
            )}
          </div>
        </Popover.Content>
      </Popover.Portal>
    </Popover.Root>
  );
}
