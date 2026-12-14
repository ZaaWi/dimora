import { createContext, useContext, useEffect, useRef, useState } from 'react';
import type { ReactNode } from 'react';
import type { Mode, Scope } from './api';
import { listScoped } from './api';
import type { S } from './api';

// ---- App context --------------------------------------------------------------------

export interface AppState {
  authenticated: boolean;
  personalEnabled: boolean;
  username: string;
  mode: Mode;
  scopes: Scope[];
  /** Scope used when creating records; never "all". */
  createScope: Scope;
  openSignIn: () => void;
  toast: (message: string, kind?: 'ok' | 'error') => void;
  go: (route: string) => void;
}

export const AppContext = createContext<AppState>(null as unknown as AppState);
export function useApp(): AppState {
  return useContext(AppContext);
}

// ---- Data hook ------------------------------------------------------------------------

export interface ListState<T> {
  rows: S<T>[];
  setRows: (update: (rows: S<T>[]) => S<T>[]) => void;
  loading: boolean;
  error: string;
  reload: () => void;
}

/** Loads a list from every active scope and exposes setRows for optimistic updates. */
export function useScopedList<T>(path: string | null, scopes: Scope[]): ListState<T> {
  const [rows, setRowsState] = useState<S<T>[]>([]);
  const [loading, setLoading] = useState(path !== null);
  const [error, setError] = useState('');
  const [tick, setTick] = useState(0);
  const seq = useRef(0);
  const key = scopes.join(',');

  useEffect(() => {
    if (path === null) {
      setRowsState([]);
      setLoading(false);
      return;
    }
    const mine = ++seq.current;
    setLoading(true);
    listScoped<T>(path, key.split(',') as Scope[]).then(
      (result) => {
        if (mine !== seq.current) return;
        setRowsState(result);
        setError('');
        setLoading(false);
      },
      (e: Error) => {
        if (mine !== seq.current) return;
        setError(e.message);
        setLoading(false);
      },
    );
  }, [path, key, tick]);

  return {
    rows,
    setRows: (update) => setRowsState((current) => update(current)),
    loading,
    error,
    reload: () => setTick((n) => n + 1),
  };
}

// ---- Transitions ----------------------------------------------------------------------

/** Mounts while open and for one transition after closing; `visible` drives the CSS class. */
export function useTransitionMount(open: boolean): { mounted: boolean; visible: boolean } {
  const [mounted, setMounted] = useState(open);
  const [visible, setVisible] = useState(false);
  useEffect(() => {
    let timer = 0;
    let frame = 0;
    if (open) {
      setMounted(true);
      frame = window.requestAnimationFrame(() => {
        frame = window.requestAnimationFrame(() => setVisible(true));
      });
    } else {
      setVisible(false);
      timer = window.setTimeout(() => setMounted(false), 170);
    }
    return () => {
      window.clearTimeout(timer);
      window.cancelAnimationFrame(frame);
    };
  }, [open]);
  return { mounted, visible };
}

export function View({ children }: { children: ReactNode }) {
  const [entered, setEntered] = useState(false);
  useEffect(() => {
    const frame = window.requestAnimationFrame(() => setEntered(true));
    return () => window.cancelAnimationFrame(frame);
  }, []);
  return <div className={'view' + (entered ? ' entered' : '')}>{children}</div>;
}

export function Modal(props: { open: boolean; onClose: () => void; title: string; wide?: boolean; className?: string; children: ReactNode }) {
  const { mounted, visible } = useTransitionMount(props.open);
  useEffect(() => {
    if (!props.open) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') props.onClose();
    };
    document.addEventListener('keydown', onKey);
    return () => document.removeEventListener('keydown', onKey);
  }, [props.open, props.onClose]);
  if (!mounted) return null;
  return (
    <div
      className={'backdrop' + (visible ? ' visible' : '')}
      onMouseDown={(e) => {
        if (e.target === e.currentTarget) props.onClose();
      }}
    >
      <div className={'modal' + (props.wide ? ' wide' : '') + (props.className ? ' ' + props.className : '')} role="dialog" aria-modal="true" aria-label={props.title}>
        <div className="modal-head">
          <h2>{props.title}</h2>
          <button className="btn ghost sm" type="button" onClick={props.onClose} aria-label="Close">
            ✕
          </button>
        </div>
        {props.children}
      </div>
    </div>
  );
}

// ---- Small components -----------------------------------------------------------------

export function ScopeBadge({ scope, show }: { scope: Scope; show: boolean }) {
  if (!show) return null;
  return <span className={'badge ' + (scope === 'home' ? 'home' : '')}>{scope === 'home' ? 'Shared' : 'Personal'}</span>;
}

export function ScopePicker({ value, onChange }: { value: Scope; onChange: (scope: Scope) => void }) {
  const app = useApp();
  if (!app.authenticated) return null;
  return (
    <div className="field">
      <label>Workspace</label>
      <select className="input" value={value} onChange={(e) => onChange(e.target.value as Scope)}>
        <option value="home">Shared</option>
        <option value="personal">Personal (private)</option>
      </select>
    </div>
  );
}

export function Loading({ what }: { what: string }) {
  return <div className="empty">Loading {what}…</div>;
}

export function ErrorBox({ message, onRetry }: { message: string; onRetry?: () => void }) {
  if (!message) return null;
  return (
    <div className="error-box">
      {message}{' '}
      {onRetry ? (
        <button className="btn sm" type="button" onClick={onRetry}>
          Retry
        </button>
      ) : null}
    </div>
  );
}

export function LockIcon({ size = 14 }: { size?: number }) {
  return (
    <svg width={size} height={size} viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
      <rect x="4" y="11" width="16" height="10" rx="2" />
      <path d="M8 11V7a4 4 0 0 1 8 0v4" />
    </svg>
  );
}

export function CheckIcon() {
  return (
    <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="3.2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
      <path d="M5 12.5l4.5 4.5L19 7.5" />
    </svg>
  );
}

export function errorMessage(e: unknown): string {
  return e instanceof Error ? e.message : 'Something went wrong';
}
