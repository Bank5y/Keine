import { useCallback, useEffect, useState, type FormEvent } from 'react';
import { toast } from 'sonner';
import { Button } from '@/components/ui/button';
import { Dialog } from '@/components/ui/dialog';
import { Input } from '@/components/ui/input';
import { Empty, ErrorBox } from '@/components/common';
import { api, ApiError } from '@/lib/api';
import {
  bytesToMBInput,
  formatStorageBytes,
  nextStorageSort,
  parseQuotaMB,
  storageSortQuery,
  type ExplorationStorage,
  type UserSort,
} from '@/lib/admin-storage';
import { credits, quota, type Account, type Plan } from '@/lib/credits';
import type { User } from '@/lib/session';
import { cn } from '@/lib/utils';

const fmtDate = (s: string) => new Date(s).toLocaleDateString('zh-CN', { year: 'numeric', month: '2-digit', day: '2-digit' });

// a user on the admin's list, with their plan, today's credit usage and exploration file storage
type Listed = User & { credits: Account; storage: ExplorationStorage };

const sortLabel: Record<UserSort, string> = {
  default: '按探索文件用量排序',
  storage_desc: '探索文件用量：从高到低',
  storage_asc: '探索文件用量：从低到高',
};

export function AdminUsers({ me }: { me: User }) {
  const [users, setUsers] = useState<Listed[] | null>(null);
  const [plans, setPlans] = useState<Plan[]>([]);
  const [sort, setSort] = useState<UserSort>('default');
  const [err, setErr] = useState('');
  const [creating, setCreating] = useState(false);
  const [resetting, setResetting] = useState<User | null>(null);
  const [toggling, setToggling] = useState<User | null>(null);
  const [editingQuota, setEditingQuota] = useState<Listed | null>(null);
  const [clearing, setClearing] = useState<Listed | null>(null);

  const load = useCallback((s: UserSort = sort) => {
    return api<{ users: Listed[] }>('GET', `/api/admin/users${storageSortQuery(s)}`)
      .then((r) => { setUsers(r.users); setErr(''); })
      .catch((e) => setErr(e.message));
  }, [sort]);

  useEffect(() => {
    void load(sort);
  }, [load, sort]);

  useEffect(() => {
    api<{ plans: Plan[] }>('GET', '/api/admin/plans').then((r) => setPlans(r.plans)).catch((e) => setErr(e.message));
  }, []);

  async function assign(u: Listed, planId: number) {
    try {
      await api('PUT', `/api/admin/users/${u.id}`, { planId });
      toast.success(`${u.username} 已改到「${plans.find((p) => p.id === planId)?.name ?? ''}」`);
      void load();
    } catch (ex) {
      toast.error(ex instanceof ApiError ? ex.message : '操作失败');
    }
  }

  async function toggle(u: User) {
    try {
      await api('PUT', `/api/admin/users/${u.id}`, { disabled: !u.disabled });
      toast.success(u.disabled ? `已启用 ${u.username}` : `已禁用 ${u.username}`);
      setToggling(null);
      void load();
    } catch (ex) {
      toast.error(ex instanceof ApiError ? ex.message : '操作失败');
    }
  }

  async function clearFiles(u: Listed) {
    try {
      const res = await api<{ deletedFiles: number; freedBytes: number }>('DELETE', `/api/admin/users/${u.id}/exploration-files`);
      toast.success(`已清理 ${u.username} 的 ${res.deletedFiles} 份探索文件快照，释放 ${formatStorageBytes(res.freedBytes)}`);
      setClearing(null);
      void load();
    } catch (ex) {
      toast.error(ex instanceof ApiError ? ex.message : '清理失败');
    }
  }

  return (
    <>
      <div className="result-bar" style={{ marginTop: 0 }}>
        <span className="count">{users ? <><b>{users.length}</b>个账号</> : '正在加载…'}</span>
        <div className="flex items-center gap-2">
          <Button size="sm" variant="ghost" onClick={() => setSort((s) => nextStorageSort(s))}>
            {sortLabel[sort]}
          </Button>
          <Button size="sm" variant="default" onClick={() => setCreating(true)}>新建账号</Button>
        </div>
      </div>
      {err ? <ErrorBox message={err} /> : null}
      {users && !users.length ? <Empty title="还没有账号" /> : null}
      <div className="ledger users">
        {users?.length ? (
          <div className="ledger-row ledger-head" aria-hidden="true">
            <span />
            <span />
            <span>套餐</span>
            <span>今日已用 / 每日额度</span>
            <button type="button" className="ledger-sort" onClick={() => setSort((s) => nextStorageSort(s))}>
              探索文件 {sort === 'storage_desc' ? '↓' : sort === 'storage_asc' ? '↑' : '↕'}
            </button>
            <span className="meta" />
            <span />
          </div>
        ) : null}
        {(users || []).map((u) => {
          const storageOver = u.storage.usedBytes > 0 && u.storage.usedBytes >= u.storage.quotaBytes;
          return (
            <div className="ledger-row" key={u.id}>
              <span className="name" title={u.username}>{u.username}{u.id === me.id ? <span className="ml-2 text-xs font-normal text-ink-3">(你)</span> : null}</span>
              <span className={cn('st', u.disabled ? 'off' : (u.role === 'admin' ? 'admin' : 'ok'))}>{u.disabled ? '已禁用' : (u.role === 'admin' ? '管理员' : '正常')}</span>
              <select className="select plan-select" aria-label={`${u.username} 的套餐`} value={u.credits.planId} onChange={(e) => void assign(u, Number(e.target.value))}>
                {plans.map((p) => <option key={p.id} value={p.id}>{p.name}</option>)}
              </select>
              <span className="used">
                <b className={cn(u.credits.remaining !== null && u.credits.remaining < 0 && 'over')}>{credits(u.credits.used)}</b> / {quota(u.credits.daily)}
              </span>
              <span className="used" title={`${u.storage.fileCount} 份快照`}>
                <b className={cn(storageOver && 'over')}>{formatStorageBytes(u.storage.usedBytes)}</b> / {formatStorageBytes(u.storage.quotaBytes)}
                {u.storage.customQuotaBytes !== null ? <span className="storage-tag">自定义</span> : null}
              </span>
              <span className="meta">注册于 {fmtDate(u.createdAt)}</span>
              <span className="acts">
                <Button size="sm" variant="ghost" onClick={() => setEditingQuota(u)}>配额</Button>
                <Button size="sm" variant="ghost" disabled={u.storage.fileCount === 0} onClick={() => setClearing(u)}>清理文件</Button>
                {/* every row has all buttons, so the columns line up; the server refuses disabling yourself */}
                <Button size="sm" variant="ghost" disabled={u.id === me.id} onClick={() => (u.disabled ? toggle(u) : setToggling(u))}>{u.disabled ? '启用' : '禁用'}</Button>
                <Button size="sm" variant="ghost" onClick={() => setResetting(u)}>重置密码</Button>
              </span>
            </div>
          );
        })}
      </div>
      <CreateDialog open={creating} onClose={() => setCreating(false)} onDone={() => { setCreating(false); void load(); }} />
      <ResetDialog user={resetting} onClose={() => setResetting(null)} />
      <QuotaDialog user={editingQuota} onClose={() => setEditingQuota(null)} onDone={() => { setEditingQuota(null); void load(); }} />
      <Dialog open={!!clearing} onOpenChange={(v) => { if (!v) setClearing(null); }} title="清理探索文件">
        <p>
          确认清理 <b>{clearing?.username}</b> 的全部探索文件快照吗？共 <b>{clearing?.storage.fileCount ?? 0}</b> 份快照，将释放 <b>{formatStorageBytes(clearing?.storage.usedBytes ?? 0)}</b> 存储空间，清理后不可恢复。
        </p>
        <div className="head-actions">
          <Button onClick={() => setClearing(null)}>取消</Button>
          <Button variant="default" onClick={() => clearing && void clearFiles(clearing)}>确认清理</Button>
        </div>
      </Dialog>
      <Dialog open={!!toggling} onOpenChange={(v) => { if (!v) setToggling(null); }} title="禁用账号">
        <p>禁用后 <b>{toggling?.username}</b> 会立即退出所有设备, 且无法再登录。之后可以重新启用。</p>
        <div className="head-actions">
          <Button onClick={() => setToggling(null)}>取消</Button>
          <Button variant="default" onClick={() => toggling && toggle(toggling)}>禁用</Button>
        </div>
      </Dialog>
    </>
  );
}

function QuotaDialog({ user, onClose, onDone }: { user: Listed | null; onClose: () => void; onDone: () => void }) {
  const [mb, setMb] = useState('');
  const [err, setErr] = useState('');
  useEffect(() => {
    if (user) {
      setMb(bytesToMBInput(user.storage.quotaBytes));
      setErr('');
    }
  }, [user]);

  async function save(quotaBytes: number | null) {
    if (!user) return;
    try {
      await api('PUT', `/api/admin/users/${user.id}/exploration-quota`, { quotaBytes });
      toast.success(quotaBytes === null
        ? `已恢复 ${user.username} 为默认配额 (${formatStorageBytes(user.storage.defaultQuotaBytes)})`
        : `已将 ${user.username} 的探索文件配额调整为 ${formatStorageBytes(quotaBytes)}`);
      onDone();
    } catch (ex) {
      setErr(ex instanceof ApiError ? ex.message : '保存失败');
    }
  }

  function submit(e: FormEvent) {
    e.preventDefault();
    const parsed = parseQuotaMB(mb);
    if (parsed === null) {
      setErr('请输入大于或等于 0 的数字 (MB)');
      return;
    }
    void save(parsed);
  }

  return (
    <Dialog open={!!user} onOpenChange={(v) => { if (!v) onClose(); }} title="探索文件空间配额">
      <form onSubmit={submit} className="mt-4">
        <p>
          为 <b>{user?.username}</b> 设置探索文件总空间上限（当前已用 {formatStorageBytes(user?.storage.usedBytes ?? 0)}，全站默认 {formatStorageBytes(user?.storage.defaultQuotaBytes ?? 50 * 1024 * 1024)}）。设为 0 将禁止写入文件，但不影响纯文本对话。
        </p>
        {err ? <ErrorBox message={err} /> : null}
        <div className="field">
          <label htmlFor="quota-mb">自定义配额 (MB)</label>
          <Input id="quota-mb" type="number" min="0" step="any" autoFocus value={mb} onChange={(e) => setMb(e.target.value)} />
        </div>
        <div className="head-actions">
          <Button onClick={onClose}>取消</Button>
          {user?.storage.customQuotaBytes !== null ? (
            <Button variant="ghost" onClick={() => void save(null)}>恢复默认</Button>
          ) : null}
          <Button type="submit" variant="default">保存</Button>
        </div>
      </form>
    </Dialog>
  );
}

function CreateDialog({ open, onClose, onDone }: { open: boolean; onClose: () => void; onDone: () => void }) {
  const [username, setUsername] = useState('');
  const [password, setPassword] = useState('');
  const [err, setErr] = useState('');
  useEffect(() => { if (open) { setUsername(''); setPassword(''); setErr(''); } }, [open]);

  async function submit(e: FormEvent) {
    e.preventDefault();
    try {
      await api('POST', '/api/users', { username: username.trim(), password });
      toast.success(`已创建 ${username.trim()}`);
      onDone();
    } catch (ex) {
      setErr(ex instanceof ApiError ? ex.message : '创建失败');
    }
  }

  return (
    <Dialog open={open} onOpenChange={(v) => { if (!v) onClose(); }} title="新建账号">
      <form onSubmit={submit} className="mt-4">
        {err ? <ErrorBox message={err} /> : null}
        <div className="field"><label htmlFor="nu">用户名</label><Input id="nu" autoFocus value={username} onChange={(e) => setUsername(e.target.value)} /></div>
        <div className="field"><label htmlFor="np">初始密码 (至少 8 个字符)</label><Input id="np" type="text" autoComplete="off" value={password} onChange={(e) => setPassword(e.target.value)} /></div>
        <div className="head-actions">
          <Button onClick={onClose}>取消</Button>
          <Button type="submit" variant="default" disabled={!username.trim() || !password}>创建</Button>
        </div>
      </form>
    </Dialog>
  );
}

function ResetDialog({ user, onClose }: { user: User | null; onClose: () => void }) {
  const [password, setPassword] = useState('');
  const [err, setErr] = useState('');
  useEffect(() => { setPassword(''); setErr(''); }, [user]);

  async function submit(e: FormEvent) {
    e.preventDefault();
    if (!user) return;
    try {
      await api('PUT', `/api/admin/users/${user.id}/password`, { password });
      toast.success(`已重置 ${user.username} 的密码`);
      onClose();
    } catch (ex) {
      setErr(ex instanceof ApiError ? ex.message : '重置失败');
    }
  }

  return (
    <Dialog open={!!user} onOpenChange={(v) => { if (!v) onClose(); }} title="重置密码">
      <form onSubmit={submit} className="mt-4">
        <p>为 <b>{user?.username}</b> 设置新密码, 请把新密码告诉对方。</p>
        {err ? <ErrorBox message={err} /> : null}
        <div className="field"><label htmlFor="rp">新密码 (至少 8 个字符)</label><Input id="rp" type="text" autoComplete="off" autoFocus value={password} onChange={(e) => setPassword(e.target.value)} /></div>
        <div className="head-actions">
          <Button onClick={onClose}>取消</Button>
          <Button type="submit" variant="default" disabled={!password}>重置</Button>
        </div>
      </form>
    </Dialog>
  );
}
