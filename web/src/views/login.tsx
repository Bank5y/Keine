import { useEffect, useId, useRef, useState, type FormEvent, type KeyboardEvent } from 'react';
import { AlertCircle, Eye, EyeOff, Loader2 } from 'lucide-react';
import { toast } from 'sonner';
import { ThemeToggle } from '@/components/masthead';
import { Button } from '@/components/ui/button';
import { api } from '@/lib/api';
import {
  classifyAuthError,
  EMPTY_FIELD_ERRORS,
  hasFieldErrors,
  validateAuthForm,
  type AuthMode,
  type LoginFieldErrors,
} from '@/lib/login-validation';
import { login } from '@/lib/session';
import { cn } from '@/lib/utils';

type FieldKey = keyof LoginFieldErrors;

function KeineCrest() {
  const maskId = useId();
  return (
    <svg className="login-watermark" viewBox="-93.9 -81.1 187.8 187.8" fill="currentColor" aria-hidden="true">
      <defs>
        <mask id={maskId} maskUnits="userSpaceOnUse" x="-999" y="-999" width="1998" height="1998">
          <rect x="-999" y="-999" width="1998" height="1998" fill="white" />
          <g fill="black" stroke="black" strokeWidth="8" strokeLinejoin="round">
            <path d="M4.6 -5.5 L7.8 -7.2 L10.8 -9.0 L13.8 -10.9 L16.7 -12.8 L19.5 -14.8 L22.3 -16.8 L24.9 -19.0 L27.5 -21.1 L30.0 -23.4 L32.4 -25.8 L34.7 -28.2 L36.9 -30.7 L38.9 -33.3 L40.9 -36.0 L42.8 -38.7 L44.6 -41.6 L46.3 -44.5 L48.0 -47.5 L49.5 -50.5 L51.0 -53.7 L52.4 -56.8 L53.7 -60.1 L55.0 -63.4 L56.1 -66.8 L52.9 -65.1 L49.8 -63.3 L46.9 -61.4 L44.0 -59.5 L41.2 -57.5 L38.4 -55.5 L35.8 -53.4 L33.2 -51.2 L30.7 -48.9 L28.3 -46.6 L26.0 -44.1 L23.8 -41.6 L21.7 -39.0 L19.7 -36.3 L17.8 -33.6 L16.0 -30.7 L14.3 -27.8 L12.7 -24.8 L11.2 -21.8 L9.7 -18.7 L8.3 -15.5 L7.0 -12.2 L5.7 -8.9 L4.6 -5.5 Z" />
            <path d="M-4.6 -5.5 L-5.7 -8.9 L-7.0 -12.2 L-8.3 -15.5 L-9.7 -18.7 L-11.2 -21.8 L-12.7 -24.8 L-14.3 -27.8 L-16.0 -30.7 L-17.8 -33.6 L-19.7 -36.3 L-21.7 -39.0 L-23.8 -41.6 L-26.0 -44.1 L-28.3 -46.6 L-30.7 -48.9 L-33.2 -51.2 L-35.8 -53.4 L-38.4 -55.5 L-41.2 -57.5 L-44.0 -59.5 L-46.9 -61.4 L-49.8 -63.3 L-52.9 -65.1 L-56.1 -66.8 L-55.0 -63.4 L-53.7 -60.1 L-52.4 -56.8 L-51.0 -53.7 L-49.5 -50.5 L-48.0 -47.5 L-46.3 -44.5 L-44.6 -41.6 L-42.8 -38.7 L-40.9 -36.0 L-38.9 -33.3 L-36.9 -30.7 L-34.7 -28.2 L-32.4 -25.8 L-30.0 -23.4 L-27.5 -21.1 L-24.9 -19.0 L-22.3 -16.8 L-19.5 -14.8 L-16.7 -12.8 L-13.8 -10.9 L-10.8 -9.0 L-7.8 -7.2 L-4.6 -5.5 Z" />
            <path d="M6.9 -2.0 L10.5 -1.6 L14.0 -1.4 L17.5 -1.3 L21.0 -1.3 L24.4 -1.4 L27.9 -1.5 L31.3 -1.8 L34.6 -2.2 L37.9 -2.6 L41.2 -3.3 L44.5 -4.0 L47.7 -4.8 L50.9 -5.8 L54.1 -6.9 L57.2 -8.2 L60.2 -9.5 L63.3 -11.0 L66.3 -12.5 L69.3 -14.2 L72.3 -16.0 L75.2 -17.8 L78.1 -19.8 L81.0 -21.8 L83.8 -24.0 L80.2 -24.4 L76.7 -24.6 L73.2 -24.7 L69.7 -24.7 L66.3 -24.7 L62.9 -24.5 L59.5 -24.2 L56.1 -23.9 L52.8 -23.4 L49.5 -22.8 L46.3 -22.0 L43.0 -21.2 L39.8 -20.2 L36.7 -19.1 L33.6 -17.9 L30.5 -16.5 L27.4 -15.1 L24.4 -13.5 L21.4 -11.8 L18.5 -10.0 L15.5 -8.2 L12.6 -6.2 L9.8 -4.2 L6.9 -2.0 Z" />
            <path d="M-6.9 -2.0 L-9.8 -4.2 L-12.6 -6.2 L-15.5 -8.2 L-18.5 -10.0 L-21.4 -11.8 L-24.4 -13.5 L-27.4 -15.1 L-30.5 -16.5 L-33.6 -17.9 L-36.7 -19.1 L-39.8 -20.2 L-43.0 -21.2 L-46.3 -22.0 L-49.5 -22.8 L-52.8 -23.4 L-56.1 -23.9 L-59.5 -24.2 L-62.9 -24.5 L-66.3 -24.7 L-69.7 -24.7 L-73.2 -24.7 L-76.7 -24.6 L-80.2 -24.4 L-83.8 -24.0 L-81.0 -21.8 L-78.1 -19.8 L-75.2 -17.8 L-72.3 -16.0 L-69.3 -14.2 L-66.3 -12.5 L-63.3 -11.0 L-60.2 -9.5 L-57.2 -8.2 L-54.1 -6.9 L-50.9 -5.8 L-47.7 -4.8 L-44.5 -4.0 L-41.2 -3.3 L-37.9 -2.6 L-34.6 -2.2 L-31.3 -1.8 L-27.9 -1.5 L-24.4 -1.4 L-21.0 -1.3 L-17.5 -1.3 L-14.0 -1.4 L-10.5 -1.6 L-6.9 -2.0 Z" />
            <path d="M4.4 5.7 L5.4 9.1 L6.6 12.5 L7.8 15.8 L9.1 19.0 L10.4 22.2 L11.8 25.3 L13.4 28.3 L15.0 31.3 L16.7 34.2 L18.5 37.0 L20.4 39.8 L22.4 42.4 L24.5 45.0 L26.7 47.5 L29.0 49.9 L31.4 52.3 L33.9 54.6 L36.5 56.8 L39.1 58.9 L41.9 61.0 L44.7 63.0 L47.6 65.0 L50.6 66.9 L53.7 68.7 L52.7 65.3 L51.6 61.9 L50.4 58.6 L49.1 55.4 L47.7 52.2 L46.3 49.1 L44.8 46.1 L43.2 43.1 L41.5 40.2 L39.7 37.4 L37.8 34.6 L35.8 32.0 L33.7 29.4 L31.4 26.9 L29.1 24.4 L26.7 22.1 L24.2 19.8 L21.6 17.6 L19.0 15.5 L16.2 13.4 L13.4 11.3 L10.5 9.4 L7.6 7.5 L4.4 5.7 Z" />
            <path d="M-4.4 5.7 L-7.6 7.5 L-10.5 9.4 L-13.4 11.3 L-16.2 13.4 L-19.0 15.5 L-21.6 17.6 L-24.2 19.8 L-26.7 22.1 L-29.1 24.4 L-31.4 26.9 L-33.7 29.4 L-35.8 32.0 L-37.8 34.6 L-39.7 37.4 L-41.5 40.2 L-43.2 43.1 L-44.8 46.1 L-46.3 49.1 L-47.7 52.2 L-49.1 55.4 L-50.4 58.6 L-51.6 61.9 L-52.7 65.3 L-53.7 68.7 L-50.6 66.9 L-47.6 65.0 L-44.7 63.0 L-41.9 61.0 L-39.1 58.9 L-36.5 56.8 L-33.9 54.6 L-31.4 52.3 L-29.0 49.9 L-26.7 47.5 L-24.5 45.0 L-22.4 42.4 L-20.4 39.8 L-18.5 37.0 L-16.7 34.2 L-15.0 31.3 L-13.4 28.3 L-11.8 25.3 L-10.4 22.2 L-9.1 19.0 L-7.8 15.8 L-6.6 12.5 L-5.4 9.1 L-4.4 5.7 Z" />
            <circle r="12" />
          </g>
        </mask>
      </defs>
      <g>
        <g mask={`url(#${maskId})`}>
          <path d="M-28.8 6.0 L28.8 6.0 L25.6 39.6 L-25.6 39.6 Z" />
          <path d="M-70.4 30.0 L-49.6 38.0 L49.6 38.0 L70.4 30.0 L62.4 52.4 L-62.4 52.4 Z" />
          <path d="M-46.4 50.8 L46.4 50.8 L44.0 92.4 L-44.0 92.4 Z" />
        </g>
        <path d="M4.6 -5.5 L7.8 -7.2 L10.8 -9.0 L13.8 -10.9 L16.7 -12.8 L19.5 -14.8 L22.3 -16.8 L24.9 -19.0 L27.5 -21.1 L30.0 -23.4 L32.4 -25.8 L34.7 -28.2 L36.9 -30.7 L38.9 -33.3 L40.9 -36.0 L42.8 -38.7 L44.6 -41.6 L46.3 -44.5 L48.0 -47.5 L49.5 -50.5 L51.0 -53.7 L52.4 -56.8 L53.7 -60.1 L55.0 -63.4 L56.1 -66.8 L52.9 -65.1 L49.8 -63.3 L46.9 -61.4 L44.0 -59.5 L41.2 -57.5 L38.4 -55.5 L35.8 -53.4 L33.2 -51.2 L30.7 -48.9 L28.3 -46.6 L26.0 -44.1 L23.8 -41.6 L21.7 -39.0 L19.7 -36.3 L17.8 -33.6 L16.0 -30.7 L14.3 -27.8 L12.7 -24.8 L11.2 -21.8 L9.7 -18.7 L8.3 -15.5 L7.0 -12.2 L5.7 -8.9 L4.6 -5.5 Z" />
        <path d="M-4.6 -5.5 L-5.7 -8.9 L-7.0 -12.2 L-8.3 -15.5 L-9.7 -18.7 L-11.2 -21.8 L-12.7 -24.8 L-14.3 -27.8 L-16.0 -30.7 L-17.8 -33.6 L-19.7 -36.3 L-21.7 -39.0 L-23.8 -41.6 L-26.0 -44.1 L-28.3 -46.6 L-30.7 -48.9 L-33.2 -51.2 L-35.8 -53.4 L-38.4 -55.5 L-41.2 -57.5 L-44.0 -59.5 L-46.9 -61.4 L-49.8 -63.3 L-52.9 -65.1 L-56.1 -66.8 L-55.0 -63.4 L-53.7 -60.1 L-52.4 -56.8 L-51.0 -53.7 L-49.5 -50.5 L-48.0 -47.5 L-46.3 -44.5 L-44.6 -41.6 L-42.8 -38.7 L-40.9 -36.0 L-38.9 -33.3 L-36.9 -30.7 L-34.7 -28.2 L-32.4 -25.8 L-30.0 -23.4 L-27.5 -21.1 L-24.9 -19.0 L-22.3 -16.8 L-19.5 -14.8 L-16.7 -12.8 L-13.8 -10.9 L-10.8 -9.0 L-7.8 -7.2 L-4.6 -5.5 Z" />
        <path d="M6.9 -2.0 L10.5 -1.6 L14.0 -1.4 L17.5 -1.3 L21.0 -1.3 L24.4 -1.4 L27.9 -1.5 L31.3 -1.8 L34.6 -2.2 L37.9 -2.6 L41.2 -3.3 L44.5 -4.0 L47.7 -4.8 L50.9 -5.8 L54.1 -6.9 L57.2 -8.2 L60.2 -9.5 L63.3 -11.0 L66.3 -12.5 L69.3 -14.2 L72.3 -16.0 L75.2 -17.8 L78.1 -19.8 L81.0 -21.8 L83.8 -24.0 L80.2 -24.4 L76.7 -24.6 L73.2 -24.7 L69.7 -24.7 L66.3 -24.7 L62.9 -24.5 L59.5 -24.2 L56.1 -23.9 L52.8 -23.4 L49.5 -22.8 L46.3 -22.0 L43.0 -21.2 L39.8 -20.2 L36.7 -19.1 L33.6 -17.9 L30.5 -16.5 L27.4 -15.1 L24.4 -13.5 L21.4 -11.8 L18.5 -10.0 L15.5 -8.2 L12.6 -6.2 L9.8 -4.2 L6.9 -2.0 Z" />
        <path d="M-6.9 -2.0 L-9.8 -4.2 L-12.6 -6.2 L-15.5 -8.2 L-18.5 -10.0 L-21.4 -11.8 L-24.4 -13.5 L-27.4 -15.1 L-30.5 -16.5 L-33.6 -17.9 L-36.7 -19.1 L-39.8 -20.2 L-43.0 -21.2 L-46.3 -22.0 L-49.5 -22.8 L-52.8 -23.4 L-56.1 -23.9 L-59.5 -24.2 L-62.9 -24.5 L-66.3 -24.7 L-69.7 -24.7 L-73.2 -24.7 L-76.7 -24.6 L-80.2 -24.4 L-83.8 -24.0 L-81.0 -21.8 L-78.1 -19.8 L-75.2 -17.8 L-72.3 -16.0 L-69.3 -14.2 L-66.3 -12.5 L-63.3 -11.0 L-60.2 -9.5 L-57.2 -8.2 L-54.1 -6.9 L-50.9 -5.8 L-47.7 -4.8 L-44.5 -4.0 L-41.2 -3.3 L-37.9 -2.6 L-34.6 -2.2 L-31.3 -1.8 L-27.9 -1.5 L-24.4 -1.4 L-21.0 -1.3 L-17.5 -1.3 L-14.0 -1.4 L-10.5 -1.6 L-6.9 -2.0 Z" />
        <path d="M4.4 5.7 L5.4 9.1 L6.6 12.5 L7.8 15.8 L9.1 19.0 L10.4 22.2 L11.8 25.3 L13.4 28.3 L15.0 31.3 L16.7 34.2 L18.5 37.0 L20.4 39.8 L22.4 42.4 L24.5 45.0 L26.7 47.5 L29.0 49.9 L31.4 52.3 L33.9 54.6 L36.5 56.8 L39.1 58.9 L41.9 61.0 L44.7 63.0 L47.6 65.0 L50.6 66.9 L53.7 68.7 L52.7 65.3 L51.6 61.9 L50.4 58.6 L49.1 55.4 L47.7 52.2 L46.3 49.1 L44.8 46.1 L43.2 43.1 L41.5 40.2 L39.7 37.4 L37.8 34.6 L35.8 32.0 L33.7 29.4 L31.4 26.9 L29.1 24.4 L26.7 22.1 L24.2 19.8 L21.6 17.6 L19.0 15.5 L16.2 13.4 L13.4 11.3 L10.5 9.4 L7.6 7.5 L4.4 5.7 Z" />
        <path d="M-4.4 5.7 L-7.6 7.5 L-10.5 9.4 L-13.4 11.3 L-16.2 13.4 L-19.0 15.5 L-21.6 17.6 L-24.2 19.8 L-26.7 22.1 L-29.1 24.4 L-31.4 26.9 L-33.7 29.4 L-35.8 32.0 L-37.8 34.6 L-39.7 37.4 L-41.5 40.2 L-43.2 43.1 L-44.8 46.1 L-46.3 49.1 L-47.7 52.2 L-49.1 55.4 L-50.4 58.6 L-51.6 61.9 L-52.7 65.3 L-53.7 68.7 L-50.6 66.9 L-47.6 65.0 L-44.7 63.0 L-41.9 61.0 L-39.1 58.9 L-36.5 56.8 L-33.9 54.6 L-31.4 52.3 L-29.0 49.9 L-26.7 47.5 L-24.5 45.0 L-22.4 42.4 L-20.4 39.8 L-18.5 37.0 L-16.7 34.2 L-15.0 31.3 L-13.4 28.3 L-11.8 25.3 L-10.4 22.2 L-9.1 19.0 L-7.8 15.8 L-6.6 12.5 L-5.4 9.1 L-4.4 5.7 Z" />
        <circle r="12" />
      </g>
    </svg>
  );
}

export function LoginView() {
  const [mode, setMode] = useState<AuthMode>('login');
  const [registrationOpen, setRegistrationOpen] = useState(false);
  const [username, setUsername] = useState('');
  const [password, setPassword] = useState('');
  const [confirm, setConfirm] = useState('');
  const [showPass, setShowPass] = useState(false);
  const [showConfirm, setShowConfirm] = useState(false);
  const [capsLock, setCapsLock] = useState(false);
  const [formErr, setFormErr] = useState('');
  const [displayedErr, setDisplayedErr] = useState('');
  const [fieldErr, setFieldErr] = useState<LoginFieldErrors>(EMPTY_FIELD_ERRORS);
  const [highlights, setHighlights] = useState<FieldKey[]>([]);
  const [shaking, setShaking] = useState<FieldKey[]>([]);
  const [busy, setBusy] = useState(false);
  const shakeTimer = useRef<number | null>(null);

  useEffect(() => {
    api<{ registrationOpen: boolean }>('GET', '/api/site')
      .then((s) => setRegistrationOpen(s.registrationOpen))
      .catch(() => {});
  }, []);

  useEffect(() => () => {
    if (shakeTimer.current !== null) window.clearTimeout(shakeTimer.current);
  }, []);

  const registering = mode === 'register' && registrationOpen;

  function triggerShake(fields: FieldKey[]) {
    if (!fields.length) return;
    setShaking([]);
    if (shakeTimer.current !== null) window.clearTimeout(shakeTimer.current);
    // Re-apply on next frame so repeated invalid submits replay the micro-shake
    window.requestAnimationFrame(() => {
      setShaking(fields);
      shakeTimer.current = window.setTimeout(() => setShaking([]), 260);
    });
  }

  function showFormError(msg: string) {
    setFormErr(msg);
    if (msg) setDisplayedErr(msg);
  }

  function switchMode(next: AuthMode) {
    if (next === mode) return;
    setMode(next);
    setConfirm('');
    setShowConfirm(false);
    setFormErr('');
    setFieldErr(EMPTY_FIELD_ERRORS);
    setHighlights([]);
    setShaking([]);
  }

  function clearFieldState(key: FieldKey) {
    if (fieldErr[key]) setFieldErr((prev) => ({ ...prev, [key]: '' }));
    if (formErr) setFormErr('');
    if (highlights.length) setHighlights([]);
  }

  function handlePasswordKey(e: KeyboardEvent<HTMLInputElement>) {
    if (typeof e.getModifierState === 'function') {
      setCapsLock(e.getModifierState('CapsLock'));
    }
  }

  async function submit(e: FormEvent) {
    e.preventDefault();
    if (busy) return;

    const activeMode: AuthMode = registering ? 'register' : 'login';
    const nextFieldErrs = validateAuthForm(activeMode, { username, password, confirm });
    if (hasFieldErrors(nextFieldErrs)) {
      const bad = (['username', 'password', 'confirm'] as FieldKey[]).filter((k) => Boolean(nextFieldErrs[k]));
      setFormErr('');
      setFieldErr(nextFieldErrs);
      setHighlights(bad);
      triggerShake(bad);
      return;
    }

    setFormErr('');
    setFieldErr(EMPTY_FIELD_ERRORS);
    setHighlights([]);
    setBusy(true);
    try {
      const cleanName = username.trim();
      if (registering) {
        await api('POST', '/api/users', { username: cleanName, password });
        toast.success('注册成功');
      }
      await login(cleanName, password);
    } catch (ex) {
      const outcome = classifyAuthError(ex);
      if (outcome.closeRegistration) setRegistrationOpen(false);
      if (outcome.formError) showFormError(outcome.formError);
      if (Object.keys(outcome.fieldErrors).length) {
        setFieldErr({ ...EMPTY_FIELD_ERRORS, ...outcome.fieldErrors });
      }
      setHighlights(outcome.highlightFields);
      triggerShake(outcome.highlightFields);
    } finally {
      setBusy(false);
    }
  }

  // Inline label-row hints (0px extra vertical space, never shifts layout)
  const usernameHint = fieldErr.username || (registering ? '最长 32 位，不含 / 或 @' : '');
  const usernameTone = fieldErr.username ? 'is-err' : '';

  const passwordHint = fieldErr.password || (capsLock ? '大写锁定已开启' : (registering ? '至少 8 个字符' : ''));
  const passwordTone = fieldErr.password ? 'is-err' : (capsLock ? 'is-warn' : '');

  const confirmMatched = registering && Boolean(confirm) && confirm === password && [...password].length >= 8;
  const confirmHint = fieldErr.confirm || (confirmMatched ? '两次输入一致' : '');
  const confirmTone = fieldErr.confirm ? 'is-err' : (confirmMatched ? 'is-ok' : '');

  const isInvalid = (key: FieldKey) => Boolean(fieldErr[key]) || highlights.includes(key);

  return (
    <div className="login-shell">
      <div className="login-tools">
        <ThemeToggle />
      </div>

      <aside className="login-aside">
        <KeineCrest />
        <div className="login-brand">
          <span className="seal" aria-hidden="true">慧</span>
          <span className="login-brand-name">Keine</span>
          <span className="login-brand-tag">PERSONAL STUDY SPACE</span>
        </div>

        <div className="login-hero">
          <div className="login-kicker">Editorial Learning</div>
          <h2 className="login-headline">
            静读、深思，
            <br />
            连缀所知。
          </h2>
        </div>

        <div className="login-colophon">Keine</div>
      </aside>

      <section className="login-panel" aria-label={registering ? '注册' : '登录'}>
        <div className="login-card">
          <div className="login-head">
            <h1>{registering ? '注册' : '登录'}</h1>
          </div>

          {/* Reserved tab track: hairline stays pinned even when /api/site toggles registrationOpen */}
          <div className="login-tabs" role={registrationOpen ? 'tablist' : undefined} aria-label={registrationOpen ? '切换登录或注册' : undefined}>
            {registrationOpen ? (
              <>
                <button
                  type="button"
                  role="tab"
                  aria-selected={!registering}
                  className={cn('login-tab', !registering && 'on')}
                  onClick={() => switchMode('login')}
                >
                  登录
                </button>
                <button
                  type="button"
                  role="tab"
                  aria-selected={registering}
                  className={cn('login-tab', registering && 'on')}
                  onClick={() => switchMode('register')}
                >
                  注册
                </button>
              </>
            ) : null}
          </div>

          <form className="login-form" onSubmit={submit} noValidate>
            <div className="login-field">
              <div className="login-field-head">
                <label htmlFor="username">用户名</label>
                <span
                  id="username-hint"
                  className={cn('login-field-msg', usernameHint && 'show', usernameTone)}
                  title={usernameHint || undefined}
                  aria-live="polite"
                >
                  {usernameHint || '\u00a0'}
                </span>
              </div>
              <div className={cn('login-input-wrap', shaking.includes('username') && 'is-shaking')}>
                <input
                  id="username"
                  type="text"
                  className={cn('login-input', isInvalid('username') && 'is-invalid')}
                  autoComplete="username"
                  autoFocus
                  placeholder="输入你的用户名"
                  value={username}
                  disabled={busy}
                  aria-invalid={isInvalid('username')}
                  aria-describedby={usernameHint ? 'username-hint' : undefined}
                  onChange={(e) => { setUsername(e.target.value); clearFieldState('username'); }}
                />
              </div>
            </div>

            <div className="login-field is-tail">
              <div className="login-field-head">
                <label htmlFor="password">密码</label>
                <span
                  id="password-hint"
                  className={cn('login-field-msg', passwordHint && 'show', passwordTone)}
                  title={passwordHint || undefined}
                  aria-live="polite"
                >
                  {passwordHint || '\u00a0'}
                </span>
              </div>
              <div className={cn('login-input-wrap', shaking.includes('password') && 'is-shaking')}>
                <input
                  id="password"
                  className={cn('login-input has-action', isInvalid('password') && 'is-invalid')}
                  type={showPass ? 'text' : 'password'}
                  autoComplete={registering ? 'new-password' : 'current-password'}
                  placeholder={registering ? '设置 8 位以上密码' : '输入密码'}
                  value={password}
                  disabled={busy}
                  aria-invalid={isInvalid('password')}
                  aria-describedby={passwordHint ? 'password-hint' : undefined}
                  onKeyDown={handlePasswordKey}
                  onKeyUp={handlePasswordKey}
                  onChange={(e) => { setPassword(e.target.value); clearFieldState('password'); }}
                />
                <button
                  type="button"
                  className="login-eye"
                  tabIndex={-1}
                  aria-label={showPass ? '隐藏密码' : '显示密码'}
                  onMouseDown={(e) => e.preventDefault()}
                  onClick={() => setShowPass((v) => !v)}
                >
                  {showPass ? <EyeOff /> : <Eye />}
                </button>
              </div>
            </div>

            {/* Smoothly folds open below password without shifting title or first two fields */}
            <div className={cn('login-fold', registering && 'open')} aria-hidden={!registering}>
              <div className="login-fold-inner">
                <div className="login-field is-tail login-fold-pad">
                  <div className="login-field-head">
                    <label htmlFor="confirm">确认密码</label>
                    <span
                      id="confirm-hint"
                      className={cn('login-field-msg', confirmHint && 'show', confirmTone)}
                      title={confirmHint || undefined}
                      aria-live="polite"
                    >
                      {confirmHint || '\u00a0'}
                    </span>
                  </div>
                  <div className={cn('login-input-wrap', shaking.includes('confirm') && 'is-shaking')}>
                    <input
                      id="confirm"
                      className={cn('login-input has-action', isInvalid('confirm') && 'is-invalid')}
                      type={showConfirm ? 'text' : 'password'}
                      autoComplete="new-password"
                      placeholder="再次输入密码"
                      value={confirm}
                      disabled={busy || !registering}
                      tabIndex={registering ? 0 : -1}
                      aria-invalid={isInvalid('confirm')}
                      aria-describedby={confirmHint ? 'confirm-hint' : undefined}
                      onKeyDown={handlePasswordKey}
                      onKeyUp={handlePasswordKey}
                      onChange={(e) => { setConfirm(e.target.value); clearFieldState('confirm'); }}
                    />
                    <button
                      type="button"
                      className="login-eye"
                      tabIndex={-1}
                      disabled={!registering}
                      aria-label={showConfirm ? '隐藏确认密码' : '显示确认密码'}
                      onMouseDown={(e) => e.preventDefault()}
                      onClick={() => setShowConfirm((v) => !v)}
                    >
                      {showConfirm ? <EyeOff /> : <Eye />}
                    </button>
                  </div>
                </div>
              </div>
            </div>

            {/* Fixed-height reserved error slot: guarantees 0px layout shift on error or re-submit */}
            <div className="login-status-slot" role="alert" aria-live="assertive">
              <div className={cn('login-status-pill', formErr && 'show')}>
                <AlertCircle aria-hidden="true" />
                <span title={displayedErr || undefined}>{displayedErr}</span>
              </div>
            </div>

            <Button type="submit" variant="default" size="block" disabled={busy} className="login-submit">
              {busy ? (
                <>
                  <Loader2 className="login-spin" aria-hidden="true" />
                  <span>正在验证…</span>
                </>
              ) : (registering ? '注册并登录' : '登录')}
            </Button>
          </form>
        </div>
      </section>
    </div>
  );
}
