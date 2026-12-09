import { describe, expect, it } from 'vitest';
import { ApiError } from '@/lib/api';
import { classifyAuthError, hasFieldErrors, validateAuthForm } from '@/lib/login-validation';

describe('validateAuthForm', () => {
  it('requires username and password in login mode', () => {
    const errs = validateAuthForm('login', { username: '   ', password: '', confirm: '' });
    expect(errs).toEqual({
      username: '请输入用户名',
      password: '请输入密码',
      confirm: '',
    });
    expect(hasFieldErrors(errs)).toBe(true);
  });

  it('allows short passwords in login mode (server validates credentials)', () => {
    const errs = validateAuthForm('login', { username: 'mokou', password: '123', confirm: '' });
    expect(hasFieldErrors(errs)).toBe(false);
  });

  it('enforces username rules, min password length, and confirmation in register mode', () => {
    expect(validateAuthForm('register', {
      username: 'mokou/admin',
      password: '1234567',
      confirm: '1234568',
    })).toEqual({
      username: '不能包含 /、@ 或控制字符',
      password: '至少 8 个字符',
      confirm: '两次输入的密码不一致',
    });

    expect(validateAuthForm('register', {
      username: 'a'.repeat(33),
      password: 'valid-password',
      confirm: 'valid-password',
    }).username).toBe('最多 32 个字符');

    // Counts Unicode runes rather than UTF-16 code units
    expect(hasFieldErrors(validateAuthForm('register', {
      username: '上白泽慧音',
      password: '😀'.repeat(8),
      confirm: '😀'.repeat(8),
    }))).toBe(false);
  });
});

describe('classifyAuthError', () => {
  it('routes invalid_credentials to the form status slot and highlights both inputs', () => {
    const out = classifyAuthError(new ApiError(401, 'invalid_credentials', '用户名或密码错误'));
    expect(out.formError).toBe('用户名或密码错误');
    expect(out.fieldErrors).toEqual({});
    expect(out.highlightFields).toEqual(['username', 'password']);
  });

  it('routes username_taken and weak_password directly to their fields', () => {
    const taken = classifyAuthError(new ApiError(409, 'username_taken', '用户名已被占用'));
    expect(taken.formError).toBe('');
    expect(taken.fieldErrors).toEqual({ username: '用户名已被占用' });
    expect(taken.highlightFields).toEqual(['username']);

    const weak = classifyAuthError(new ApiError(400, 'weak_password', '密码至少 8 个字符'));
    expect(weak.formError).toBe('');
    expect(weak.fieldErrors).toEqual({ password: '密码至少 8 个字符' });
  });

  it('signals registration_closed and preserves the server message', () => {
    const closed = classifyAuthError(new ApiError(403, 'registration_closed', '本站已关闭注册, 请联系管理员创建账号'));
    expect(closed.closeRegistration).toBe(true);
    expect(closed.formError).toContain('关闭注册');
  });

  it('falls back cleanly for unknown network errors', () => {
    const out = classifyAuthError(new TypeError('Failed to fetch'));
    expect(out.formError).toBe('请求失败，请稍后重试');
    expect(out.highlightFields).toEqual([]);
  });
});
