import Admin from './modules/Admin';
import Account from './modules/Account';
import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import type { FormEvent } from 'react';
import { ApiError, onUnauthorized, request, scopesFor, identify } from './api';
import type { Identity, Mode } from './api';
import { AppContext, Modal, errorMessage } from './ui';
import type { AppState } from './ui';

import Botany from './modules/Botany';
import Inventory from './modules/Inventory';
import Chores from './modules/Chores';
import Cassetto from './modules/Cassetto';
import Vitals from './modules/Vitals';
import QuickSearch from './QuickSearch';

const ROUTES = [
  { id: 'botany', label: 'Botany', icon: '❀' },
  { id: 'inventory', label: 'Inventory', icon: '▦' },
  { id: 'chores', label: 'Chores', icon: '✓' },
  { id: 'cassetto', label: 'Cassetto', icon: '▤' },
  { id: 'vitals', label: 'Vitals', icon: '♥' },
  { id: 'admin', label: 'Admin', icon: '⚙' },
];

const MODES: { id: Mode; label: string }[] = [
  { id: 'home', label: 'Shared' },
  { id: 'personal', label: 'Personal' },
  { id: 'all', label: 'All' },
];

function currentRoute(): string {
  const id = window.location.hash.replace(/^#\/?/, '').split('?')[0];
  return id === 'account' || ROUTES.some((r) => r.id === id) ? id : 'portal';
}

interface ToastItem {
  id: number;
  message: string;
  kind: 'ok' | 'error';
  visible: boolean;
}

export default function App() {
  const [identity, setIdentity] = useState<Identity | null>(null);
  const [requested, setRoute] = useState(currentRoute());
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

  const [failed, setFailed] = useState(false);
  const [denied, setDenied] = useState(false);
  const generation = useRef(0);
  const refreshIdentity = useCallback(() => {
    const seq = ++generation.current;
    setFailed(false);
    setDenied(false);
    request<Identity>('GET', '/api/v1/auth/me', 'home').then(
      (me) => {
        if (seq !== generation.current) return;
        identify(me.user?.id || '');
        setIdentity(me);
      },
      (err) => {
        if (seq !== generation.current) return;
        identify('');
        setIdentity(null);
        if (err instanceof ApiError && err.status === 401) {
          request<Identity>('GET', '/api/v1/auth/me', 'home').then(
            (me) => {
              if (seq === generation.current) {
                identify(me.user?.id || '');
                setIdentity(me);
              }
            },
            () => setFailed(true),
          );
        } else if (err instanceof ApiError && err.status === 403) setDenied(true);
        else setFailed(true);
      },
    );
  }, []);
  useEffect(() => {
    refreshIdentity();
    const onHash = () => {
      setRoute(currentRoute());
      setSearchOpen(false);
      refreshIdentity();
    };
    window.addEventListener('hashchange', onHash);
    window.addEventListener('focus', refreshIdentity);
    const timer = window.setInterval(refreshIdentity, 60000);
    return () => {
      window.removeEventListener('hashchange', onHash);
      window.removeEventListener('focus', refreshIdentity);
      window.clearInterval(timer);
    };
  }, [refreshIdentity]);
  useEffect(
    () =>
      onUnauthorized(() => {
        identify('');
        setIdentity(null);
        refreshIdentity();
      }),
    [refreshIdentity],
  );
  const allowed = identity?.allowed_apps || [];
  const guest = !identity || (!identity.authenticated && !allowed.length);
  const route =
    allowed.includes(requested) || (requested === 'account' && identity?.authenticated)
      ? requested
      : 'portal';
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (!guest && (e.metaKey || e.ctrlKey) && (e.key === 'k' || e.key === 'K')) {
        e.preventDefault();
        setSearchOpen((open) => !open);
      }
    };
    document.addEventListener('keydown', onKey);
    return () => document.removeEventListener('keydown', onKey);
  }, [guest]);

  const authenticated = !!identity && identity.authenticated;
  const hybrid = ['botany', 'inventory', 'chores'].includes(route);
  const user = identity?.user;
  const effectiveMode: Mode = authenticated ? (hybrid ? mode : 'personal') : 'home';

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
    setToasts((list) =>
      list.filter((t) => t.message !== message).concat({ id, message, kind, visible: false }),
    );
    window.setTimeout(
      () => setToasts((list) => list.map((t) => (t.id === id ? { ...t, visible: true } : t))),
      20,
    );
    window.setTimeout(
      () => setToasts((list) => list.map((t) => (t.id === id ? { ...t, visible: false } : t))),
      2800,
    );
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

  const signOut = async () => {
    try {
      await request('DELETE', '/api/v1/auth/session', 'personal');
      identify('');
      setIdentity(null);
      setSearchOpen(false);
      refreshIdentity();
      go('portal');
      toast('Signed out');
    } catch (e) {
      toast(errorMessage(e), 'error');
    }
  };

  if (!identity)
    return (
      <main className="entry">
        {denied ? (
          <p role="alert">Network access denied.</p>
        ) : failed ? (
          <button className="btn" onClick={refreshIdentity}>
            Connection failed · Retry
          </button>
        ) : (
          <p>Opening Dimora…</p>
        )}
      </main>
    );
  if (guest)
    return (
      <main className="entry">
        <section className="card">
          <div className="brand">
            <span className="brand-mark">⌂</span>Dimora
          </div>
          {identity.blocked || !identity.personal_enabled ? (
            <p>Sign-in is unavailable on this network.</p>
          ) : (
            <SignIn
              inline
              open
              onClose={() => {}}
              onDone={() => {
                setSearchOpen(false);
                go('portal');
                refreshIdentity();
              }}
            />
          )}
        </section>
      </main>
    );
  const title = ROUTES.find((r) => r.id === route);
  let view;
  switch (route) {
    case 'admin':
    case 'account':
      view = !user ? (
        <button className="btn primary" onClick={app.openSignIn}>
          Sign in to continue
        </button>
      ) : route === 'account' ? (
        <Account key={user.id} name={user.display_name} refresh={refreshIdentity} />
      ) : user.is_admin === true ? (
        <Admin key={user.id} current={user.id} />
      ) : (
        <p>Administrator access required.</p>
      );
      break;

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
      view = <Launcher identity={identity} />;
  }

  return (
    <AppContext.Provider value={app}>
      <header className="topbar">
        {route !== 'portal' && (
          <a href="#/portal" className="btn sm back">
            ‹ Portal
          </a>
        )}
        <div className="brand">
          <span className="brand-mark">{title?.icon || (route === 'account' ? '●' : '⌂')}</span>
          {title?.label || (route === 'account' ? 'Account' : 'Dimora')}
        </div>
        <button
          className="btn sm"
          type="button"
          onClick={() => setSearchOpen(true)}
          aria-label="Quick search"
        >
          Search<span className="kbd">{/Mac|iPhone|iPad/.test(navigator.platform) ? '⌘K' : 'Ctrl K'}</span>
        </button>
        <div className="spacer" />
        <div className="actions">
          {authenticated ? (
            <>
              {hybrid && <WorkspaceSwitcher mode={effectiveMode} onChange={setMode} />}
              <a href="#/account" title="My account" className="pill account-link">
                {user?.display_name || app.username}
              </a>
              <button className="btn sm ghost" type="button" onClick={signOut}>
                Sign out
              </button>
            </>
          ) : (
            <>
              <span className="pill" title="Network access">
                <span className="dot" />
                {identity.tier === 'family_lan' ? 'Trusted LAN' : 'Guest'}
              </span>
              <button className="btn sm" type="button" onClick={() => setSignInOpen(true)}>
                Sign In
              </button>
            </>
          )}
        </div>
      </header>

      <div className="shell">
        <main className="main" key={user?.id || identity.tier}>
          {view}
        </main>
      </div>

      <SignIn
        open={signInOpen}
        onClose={() => setSignInOpen(false)}
        onDone={() => {
          setSignInOpen(false);
          refreshIdentity();
          toast('Signed in');
        }}
      />
      <QuickSearch
        key={(user?.id || '') + allowed.join(',')}
        allowed={allowed}
        open={searchOpen}
        onClose={() => setSearchOpen(false)}
      />
      <div className="toasts" aria-live="polite">
        {toasts.map((t) => (
          <div
            key={t.id}
            className={'toast' + (t.kind === 'error' ? ' error' : '') + (t.visible ? ' visible' : '')}
          >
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
      <span
        className="thumb"
        style={{
          transform: 'translateX(' + index * 70 + 'px)',
          WebkitTransform: 'translateX(' + index * 70 + 'px)',
        }}
      />
      {MODES.map((m) => (
        <button
          key={m.id}
          type="button"
          className={mode === m.id ? 'active' : ''}
          onClick={() => onChange(m.id)}
        >
          {m.label}
        </button>
      ))}
    </div>
  );
}

function SignIn(props: { inline?: boolean; open: boolean; onClose: () => void; onDone: () => void }) {
  const [username, setUsername] = useState('');
  const [password, setPassword] = useState('');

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
    request('POST', '/api/v1/auth/login', 'home', { username, password }).then(
      () => {
        setBusy(false);
        props.onDone();
      },
      (err: unknown) => {
        setBusy(false);
        setError(
          err instanceof ApiError && err.status === 401
            ? 'Wrong username or password'
            : err instanceof ApiError && err.status === 403
              ? 'Sign-in is unavailable on this network'
              : errorMessage(err),
        );
      },
    );
  };

  const form = (
    <form onSubmit={submit}>
      {error ? <div className="error-box">{error}</div> : null}
      <div className="field">
        <label htmlFor="su">Username</label>
        <input
          id="su"
          className="input"
          autoFocus
          autoCapitalize="none"
          autoCorrect="off"
          value={username}
          onChange={(e) => setUsername(e.target.value)}
        />
      </div>
      <div className="field">
        <label htmlFor="sp">Password</label>
        <input
          id="sp"
          className="input"
          type="password"
          value={password}
          onChange={(e) => setPassword(e.target.value)}
        />
      </div>
      <div className="modal-actions">
        <button className="btn primary" type="submit" disabled={busy || !username || !password}>
          {busy ? 'Please wait…' : 'Sign in'}
        </button>
      </div>
    </form>
  );
  return props.inline ? (
    <>
      <h1>Sign in</h1>
      {form}
    </>
  ) : (
    <Modal open={props.open} onClose={props.onClose} title="Sign in">
      {form}
    </Modal>
  );
}

const tiles: Record<string, [string, string]> = {
  botany: ['Plant care and readings', 'M5 19C1 6 13 5 21 3c0 12-5 19-16 16ZM3 21l12-12'],
  inventory: ['Locations, items and stock levels', 'M3 7l9-5 9 5v10l-9 5-9-5ZM3 7l9 5 9-5M12 12v10M8 4l9 5'],
  chores: ['Tasks and grocery lists', 'M3 6l2 2 4-5M3 16l2 2 4-5M12 6h9M12 16h9'],
  cassetto: ['Files, albums and sharing', 'M2 6a2 2 0 0 1 2-2h5l3 3h8a2 2 0 0 1 2 2v10H2ZM2 11h20'],
  vitals: ['Check-ins and workouts', 'M2 12h5l3-8 4 16 3-8h5'],
  admin: ['Users, network rules and services', 'M3 6h4m4 0h10M3 18h10m4 0h4M7 4h4v4H7zM13 16h4v4h-4z'],
};
const summaries: Record<string, [string, string, string?]> = {
  botany: ['botany/count', 'plants', 'count'],
  inventory: ['inventory/count', 'items', 'count'],
  chores: ['chores/count', 'tasks', 'count'],
  cassetto: ['cassetto/summary', 'files', 'total_items'],
  vitals: ['vitals/summary?days=7', 'check-ins this week', 'checkins_count'],

  admin: ['admin/users', 'accounts'],
};
function Launcher({ identity }: { identity: Identity }) {
  return (
    <div className="launcher">
      <div className="page-head">
        <h1>Portal</h1>
        <div className="spacer" />
        <span className="muted">{identity.network_label}</span>
      </div>
      <div className="cards">
        {ROUTES.filter((r) => identity.allowed_apps.includes(r.id)).map((r) => (
          <Tile key={r.id} appKey={r.id} />
        ))}
      </div>
      {!identity.allowed_apps.length && <p>No apps have been assigned yet.</p>}
    </div>
  );
}
function Tile({ appKey }: { appKey: string }) {
  const route = ROUTES.find((r) => r.id === appKey)!;
  const [badge, setBadge] = useState('…');
  useEffect(() => {
    let live = true;
    const [path, label, key] = summaries[appKey];
    const load = () =>
      request<unknown[] | Record<string, number>>(
        'GET',
        '/api/v1/' + path,
        ['admin', 'vitals', 'cassetto'].includes(appKey) ? 'personal' : 'home',
      ).then(
        (data) => {
          if (!live) return;
          const count = Array.isArray(data) ? data.length : data[key!];
          setBadge(count + ' ' + (count === 1 ? label.replace(/s( |$)/, '$1') : label));
        },
        () => {
          if (live) setBadge('Unavailable');
        },
      );
    load();
    const t = window.setInterval(load, 45000);
    return () => {
      live = false;
      window.clearInterval(t);
    };
  }, [appKey]);
  return (
    <a className={'card tile ' + appKey} href={'#/' + appKey}>
      <span className="brand-mark">
        <svg
          aria-hidden="true"
          width="28"
          height="28"
          viewBox="0 0 24 24"
          fill="none"
          stroke="currentColor"
          strokeWidth="1.8"
          strokeLinecap="round"
          strokeLinejoin="round"
        >
          <path d={tiles[appKey][1]} />
        </svg>
      </span>
      <span className="grow">
        <strong>{route.label}</strong>
        <small className="muted">{tiles[appKey][0]}</small>
        <small className="count">{badge}</small>
      </span>
    </a>
  );
}
