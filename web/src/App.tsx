import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import type { FormEvent } from 'react';
import { ApiError, getToken, onUnauthorized, request, scopesFor, setToken } from './api';
import type { Identity, Mode, Session } from './api';
import { AppContext, LockIcon, Modal, errorMessage } from './ui';
import type { AppState } from './ui';
import Overview from './modules/Overview';
import Botany from './modules/Botany';
import Inventory from './modules/Inventory';
import Chores from './modules/Chores';
import Cassetto from './modules/Cassetto';
import Vitals from './modules/Vitals';
import QuickSearch from './QuickSearch';

const ROUTES = [
  { id: 'overview', label: 'Overview', icon: '◎' },
  { id: 'botany', label: 'Botany', icon: '❀' },
  { id: 'inventory', label: 'Inventory', icon: '▦' },
  { id: 'chores', label: 'Chores', icon: '✓' },
  { id: 'cassetto', label: 'Cassetto', icon: '▤' },
  { id: 'vitals', label: 'Vitals', icon: '♥' },
];

const MODES: { id: Mode; label: string }[] = [
  { id: 'home', label: 'Home' },
  { id: 'personal', label: 'Personal' },
  { id: 'all', label: 'All' },
];

function currentRoute(): string {
  const id = window.location.hash.replace(/^#\/?/, '').split('?')[0];
  return ROUTES.some((r) => r.id === id) ? id : 'overview';
}

interface ToastItem {
  id: number;
  message: string;
  kind: 'ok' | 'error';
  visible: boolean;
}

export default function App() {
  const [identity, setIdentity] = useState<Identity | null>(null);
  const [route, setRoute] = useState(currentRoute());
  const [mode, setModeState] = useState<Mode>(() => {
    try {
      const saved = window.localStorage.getItem('home-keep.mode');
      return saved === 'personal' || saved === 'all' ? saved : 'home';
    } catch (e) {
      return 'home';
    }
  });
  const [signInOpen, setSignInOpen] = useState(false);
  const [searchOpen, setSearchOpen] = useState(false);
  const [toasts, setToasts] = useState<ToastItem[]>([]);
  const toastId = useRef(0);

  const refreshIdentity = useCallback(() => {
    request<Identity>('GET', '/api/v1/auth/me', 'personal').then(
      (me) => setIdentity(me),
      () => {
        // No usable token: fall back to anonymous Home mode.
        if (getToken()) setToken('');
        request<Identity>('GET', '/api/v1/auth/me', 'home').then(setIdentity, () =>
          setIdentity({
            authenticated: false,
            mode: 'home',
            personal_enabled: false,
            workspace: { id: '', kind: 'home' },
            user: null,
          }),
        );
      },
    );
  }, []);

  // /auth/me is requested with the Personal header only when a token exists.
  useEffect(() => {
    if (getToken()) refreshIdentity();
    else request<Identity>('GET', '/api/v1/auth/me', 'home').then(setIdentity, () => undefined);
  }, [refreshIdentity]);

  useEffect(() => {
    const onHash = () => setRoute(currentRoute());
    window.addEventListener('hashchange', onHash);
    return () => window.removeEventListener('hashchange', onHash);
  }, []);

  useEffect(
    () =>
      onUnauthorized(() => {
        setToken('');
        setIdentity((me) => (me ? { ...me, authenticated: false, mode: 'home', user: null } : me));
      }),
    [],
  );

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if ((e.metaKey || e.ctrlKey) && (e.key === 'k' || e.key === 'K')) {
        e.preventDefault();
        setSearchOpen((open) => !open);
      }
    };
    document.addEventListener('keydown', onKey);
    return () => document.removeEventListener('keydown', onKey);
  }, []);

  const authenticated = !!identity && identity.authenticated;
  const effectiveMode: Mode = authenticated ? mode : 'home';

  const setMode = (next: Mode) => {
    setModeState(next);
    try {
      window.localStorage.setItem('home-keep.mode', next);
    } catch (e) {
      /* ignore */
    }
  };

  const toast = useCallback((message: string, kind: 'ok' | 'error' = 'ok') => {
    const id = ++toastId.current;
    setToasts((list) => list.concat({ id, message, kind, visible: false }));
    window.setTimeout(() => setToasts((list) => list.map((t) => (t.id === id ? { ...t, visible: true } : t))), 20);
    window.setTimeout(() => setToasts((list) => list.map((t) => (t.id === id ? { ...t, visible: false } : t))), 2800);
    window.setTimeout(() => setToasts((list) => list.filter((t) => t.id !== id)), 3000);
  }, []);

  const go = useCallback((id: string) => {
    window.location.hash = '#/' + id;
  }, []);

  const app: AppState = useMemo(
    () => ({
      authenticated,
      personalEnabled: !!identity && identity.personal_enabled,
      username: identity && identity.user ? identity.user.username : '',
      mode: effectiveMode,
      scopes: scopesFor(effectiveMode, authenticated),
      createScope: effectiveMode === 'personal' ? 'personal' : 'home',
      openSignIn: () => setSignInOpen(true),
      toast,
      go,
    }),
    [authenticated, identity, effectiveMode, toast, go],
  );

  const signOut = () => {
    request('DELETE', '/api/v1/auth/session', 'personal').then(undefined, () => undefined);
    setToken('');
    setIdentity((me) => (me ? { ...me, authenticated: false, mode: 'home', user: null } : me));
    toast('Signed out');
  };

  let view;
  switch (route) {
    case 'botany':
      view = <Botany key="botany" />;
      break;
    case 'inventory':
      view = <Inventory key="inventory" />;
      break;
    case 'chores':
      view = <Chores key="chores" />;
      break;
    case 'cassetto':
      view = <Cassetto />;
      break;
    case 'vitals':
      view = <Vitals key="vitals" />;
      break;
    default:
      view = <Overview key="overview" />;
  }

  return (
    <AppContext.Provider value={app}>
      <header className="topbar">
        <div className="brand">
          <span className="brand-mark" aria-hidden="true">
            ⌂
          </span>
          Dimora
        </div>
        <button className="btn sm" type="button" onClick={() => setSearchOpen(true)} aria-label="Quick search">
          Search<span className="kbd">{/Mac|iPhone|iPad/.test(navigator.platform) ? '⌘K' : 'Ctrl K'}</span>
        </button>
        <div className="spacer" />
        <div className="actions">
          {authenticated ? (
            <>
              <WorkspaceSwitcher mode={effectiveMode} onChange={setMode} />
              <span className="small muted">{app.username}</span>
              <button className="btn sm ghost" type="button" onClick={signOut}>
                Sign out
              </button>
            </>
          ) : (
            <>
              <span className="pill" title="Shared household workspace on the home network">
                <span className="dot" />
                Home
              </span>
              <button className="btn sm" type="button" onClick={() => setSignInOpen(true)}>
                Sign In
              </button>
            </>
          )}
        </div>
      </header>

      <div className="shell">
        <nav className="nav" aria-label="Sections">
          {ROUTES.map((r) => (
            <a key={r.id} href={'#/' + r.id} className={'nav-item' + (route === r.id ? ' active' : '')}>
              <span className="icon" aria-hidden="true">
                {r.icon}
              </span>
              {r.label}
              {(r.id === 'vitals' || r.id === 'cassetto') && !authenticated ? (
                <span className="lock" title={'Sign in to use ' + r.label}>
                  <LockIcon />
                </span>
              ) : null}
            </a>
          ))}
        </nav>
        <main className="main">{view}</main>
      </div>

      <SignIn open={signInOpen} onClose={() => setSignInOpen(false)} personalEnabled={app.personalEnabled} onDone={(s) => {
        setToken(s.token);
        setSignInOpen(false);
        refreshIdentity();
        toast('Signed in');
      }} />
      <QuickSearch open={searchOpen} onClose={() => setSearchOpen(false)} />
      <div className="toasts" aria-live="polite">
        {toasts.map((t) => (
          <div key={t.id} className={'toast' + (t.kind === 'error' ? ' error' : '') + (t.visible ? ' visible' : '')}>
            {t.message}
          </div>
        ))}
      </div>
    </AppContext.Provider>
  );
}

function WorkspaceSwitcher({ mode, onChange }: { mode: Mode; onChange: (m: Mode) => void }) {
  const index = MODES.findIndex((m) => m.id === mode);
  return (
    <div className="seg" role="group" aria-label="Workspace">
      <span className="thumb" style={{ transform: 'translateX(' + index * 70 + 'px)', WebkitTransform: 'translateX(' + index * 70 + 'px)' }} />
      {MODES.map((m) => (
        <button key={m.id} type="button" className={mode === m.id ? 'active' : ''} onClick={() => onChange(m.id)}>
          {m.label}
        </button>
      ))}
    </div>
  );
}

function SignIn(props: { open: boolean; onClose: () => void; personalEnabled: boolean; onDone: (s: Session) => void }) {
  const [username, setUsername] = useState('');
  const [password, setPassword] = useState('');
  const [registering, setRegistering] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');

  useEffect(() => {
    if (!props.open) {
      setPassword('');
      setError('');
    }
  }, [props.open]);

  const submit = (e: FormEvent) => {
    e.preventDefault();
    setBusy(true);
    setError('');
    request<Session>('POST', registering ? '/api/v1/auth/register' : '/api/v1/auth/login', 'home', { username, password }).then(
      (session) => {
        setBusy(false);
        props.onDone(session);
      },
      (err: unknown) => {
        setBusy(false);
        setError(
          err instanceof ApiError && err.status === 401
            ? 'Wrong username or password'
            : err instanceof ApiError && err.status === 403
              ? 'Personal mode is not enabled on this server'
              : errorMessage(err),
        );
      },
    );
  };

  return (
    <Modal open={props.open} onClose={props.onClose} title={registering ? 'Create account' : 'Sign in'}>
      <form onSubmit={submit}>
        <p className="muted small" style={{ marginBottom: 12 }}>
          Signing in opens your Personal workspace (private chores, vitals and more). The shared Home workspace needs no account.
        </p>
        {error ? <div className="error-box">{error}</div> : null}
        <div className="field">
          <label htmlFor="su">Username</label>
          <input id="su" className="input" autoFocus autoCapitalize="none" autoCorrect="off" value={username} onChange={(e) => setUsername(e.target.value)} />
        </div>
        <div className="field">
          <label htmlFor="sp">Password {registering ? '(12–72 characters)' : ''}</label>
          <input id="sp" className="input" type="password" value={password} onChange={(e) => setPassword(e.target.value)} />
        </div>
        <div className="modal-actions">
          {props.personalEnabled ? (
            <button type="button" className="btn ghost" onClick={() => setRegistering(!registering)}>
              {registering ? 'I have an account' : 'Create account'}
            </button>
          ) : null}
          <button className="btn primary" type="submit" disabled={busy || !username || !password}>
            {busy ? 'Please wait…' : registering ? 'Create account' : 'Sign in'}
          </button>
        </div>
      </form>
    </Modal>
  );
}
