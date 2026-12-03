import { afterEach, expect, test, vi } from 'vitest';
import { login } from './session';

afterEach(() => { vi.unstubAllGlobals(); });

test('signing in loads what only /api/me says', async () => {
  const account = { id: 1, username: 'admin', role: 'admin' };
  const fetched = vi.fn(async (path: string) => new Response(JSON.stringify(path === '/api/me' ? { ...account, aiAvailable: true } : account)));
  vi.stubGlobal('fetch', fetched);
  await login('admin', 'password');
  expect(fetched.mock.calls.map(([path]) => path)).toEqual(['/api/session', '/api/me']);
});
