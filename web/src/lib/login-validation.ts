import { ApiError } from '@/lib/api';

export type AuthMode = 'login' | 'register';

export interface LoginFieldErrors {
  username: string;
  password: string;
  confirm: string;
}

export const EMPTY_FIELD_ERRORS: LoginFieldErrors = {
  username: '',
  password: '',
  confirm: '',
};

const MAX_USERNAME_LEN = 32;
const MIN_PASSWORD_LEN = 8;

function runeLength(s: string): number {
  return [...s].length;
}

function hasInvalidUsernameChar(s: string): boolean {
  for (const ch of s) {
    const code = ch.codePointAt(0) ?? 0;
    if (code < 0x20 || code === 0x7f || ch === '/' || ch === '@') return true;
  }
  return false;
}

/**
 * Validates login / registration form inputs before sending a request.
 * Rules mirror internal/auth/password.go so errors surface immediately
 * in the field's fixed-height inline slot without layout shifts.
 */
export function validateAuthForm(
  mode: AuthMode,
  input: { username: string; password: string; confirm: string },
): LoginFieldErrors {
  const errs: LoginFieldErrors = { ...EMPTY_FIELD_ERRORS };
  const name = input.username.trim();

  if (!name) {
    errs.username = '请输入用户名';
  } else if (mode === 'register') {
    if (runeLength(name) > MAX_USERNAME_LEN) {
      errs.username = `最多 ${MAX_USERNAME_LEN} 个字符`;
    } else if (hasInvalidUsernameChar(name)) {
      errs.username = '不能包含 /、@ 或控制字符';
    }
  }

  if (!input.password) {
    errs.password = '请输入密码';
  } else if (mode === 'register' && runeLength(input.password) < MIN_PASSWORD_LEN) {
    errs.password = `至少 ${MIN_PASSWORD_LEN} 个字符`;
  }

  if (mode === 'register') {
    if (!input.confirm) {
      errs.confirm = '请再次输入密码';
    } else if (input.confirm !== input.password) {
      errs.confirm = '两次输入的密码不一致';
    }
  }

  return errs;
}

export function hasFieldErrors(errs: LoginFieldErrors): boolean {
  return Boolean(errs.username || errs.password || errs.confirm);
}

export interface AuthErrorOutcome {
  formError: string;
  fieldErrors: Partial<LoginFieldErrors>;
  highlightFields: Array<keyof LoginFieldErrors>;
  closeRegistration?: boolean;
}

/**
 * Maps an API or network exception from /api/session or /api/users into
 * either field-scoped or form-scoped feedback.
 */
export function classifyAuthError(ex: unknown): AuthErrorOutcome {
  if (ex instanceof ApiError) {
    switch (ex.code) {
      case 'username_taken':
        return {
          formError: '',
          fieldErrors: { username: ex.message || '用户名已被占用' },
          highlightFields: ['username'],
        };
      case 'invalid_username':
        return {
          formError: '',
          fieldErrors: { username: '最长 32 位，不含 / 或 @' },
          highlightFields: ['username'],
        };
      case 'weak_password':
        return {
          formError: '',
          fieldErrors: { password: ex.message || `至少 ${MIN_PASSWORD_LEN} 个字符` },
          highlightFields: ['password'],
        };
      case 'invalid_credentials':
        return {
          formError: ex.message || '用户名或密码错误',
          fieldErrors: {},
          highlightFields: ['username', 'password'],
        };
      case 'registration_closed':
        return {
          formError: ex.message || '本站已关闭注册，请联系管理员创建账号',
          fieldErrors: {},
          highlightFields: [],
          closeRegistration: true,
        };
      default:
        return {
          formError: ex.message || '请求失败',
          fieldErrors: {},
          highlightFields: [],
        };
    }
  }
  return {
    formError: '请求失败，请稍后重试',
    fieldErrors: {},
    highlightFields: [],
  };
}
