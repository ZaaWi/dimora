import { useState, useEffect } from 'react';
import { request, fileSize } from '../api';
import type { Identity } from '../api';
import { View, Modal, useApp, errorMessage } from '../ui';

type Member = NonNullable<Identity['user']> & {
  disabled: boolean;
  created_at: string;
  last_login_at: string | null;
  active_sessions: number;
  item_count: number;
  total_bytes: number;
  local_bytes: number;
};
const path = '/api/v1/admin/users';

export default function Admin({ current }: { current: string }) {
  const [members, setMembers] = useState<Member[]>();
  const [error, setError] = useState('');
  const [edit, setEdit] = useState<Member | null>();
  const [version, reload] = useState(0);
  useEffect(() => {
    let live = true;
    request<Member[]>('GET', path, 'personal').then(
      (data) => {
        if (live) {
          setMembers(data);
          setError('');
        }
      },
      (e) => {
        if (live) {
          setMembers(undefined);
          setError(errorMessage(e));
        }
      },
    );
    return () => {
      live = false;
    };
  }, [version]);
  return (
    <View>
      <div className="page-head">
        <h1>Family accounts</h1>
        <div className="spacer" />
        <button className="btn primary" onClick={() => setEdit(null)}>
          Add member
        </button>
      </div>
      {error ? (
        <div role="alert" className="error-box">
          {error}{' '}
          <button className="btn sm" onClick={() => reload(version + 1)}>
            Retry
          </button>
        </div>
      ) : !members ? (
        <p>Loading accounts…</p>
      ) : null}
      <div className="cards">
        {members?.map((m) => (
          <section key={m.id} className="card member">
            <div className="page-head">
              <h2>{m.display_name || m.username}</h2>
              <span className="pill">{m.disabled ? 'Disabled' : m.is_admin ? 'Admin' : 'Member'}</span>
            </div>
            <p className="muted small">
              @{m.username} · Joined {new Date(m.created_at).toLocaleDateString()}
            </p>
            <p className="small">
              {m.last_login_at
                ? 'Last sign-in ' + new Date(m.last_login_at).toLocaleString()
                : 'No sign-ins yet'}{' '}
              · {m.active_sessions} active {m.active_sessions === 1 ? 'session' : 'sessions'}
            </p>
            <div className="member-usage">
              <strong>Cassetto</strong>
              <p>
                {m.item_count} {m.item_count === 1 ? 'item' : 'items'} · {fileSize(m.total_bytes)} total ·{' '}
                {fileSize(m.local_bytes)} local
              </p>
            </div>
            {m.id === current ? (
              <a className="btn" href="#/account">
                My account
              </a>
            ) : (
              <button className="btn" onClick={() => setEdit(m)}>
                Manage
              </button>
            )}
          </section>
        ))}
      </div>
      {edit !== undefined && (
        <Editor member={edit} close={() => setEdit(undefined)} refresh={() => reload(version + 1)} />
      )}
    </View>
  );
}

function Editor({
  member,
  close,
  refresh,
}: {
  member: Member | null;
  close: () => void;
  refresh: () => void;
}) {
  const app = useApp();
  const [username, setUsername] = useState(member?.username || '');
  const [name, setName] = useState(member?.display_name || '');
  const [password, setPassword] = useState('');
  const [admin, setAdmin] = useState(member?.is_admin || false);
  const [disabled, setDisabled] = useState(member?.disabled || false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  async function save(remove: boolean) {
    if (
      remove &&
      !window.confirm(
        'Delete @' + username + ' and all personal records and local files? This cannot be undone.',
      )
    )
      return;
    setBusy(true);
    setError('');
    try {
      const changes = { display_name: name.trim(), is_admin: admin };
      if (member) {
        await request(
          remove ? 'DELETE' : 'PATCH',
          path + '/' + member.id,
          'personal',
          remove
            ? undefined
            : {
                display_name: changes.display_name === member.display_name ? undefined : changes.display_name,
                is_admin: admin === member.is_admin ? undefined : admin,
                disabled: disabled === member.disabled ? undefined : disabled,
                password: password || undefined,
              },
        );
      } else await request('POST', path, 'personal', { ...changes, username, password });
      app.toast(remove ? 'Account deleted' : member ? 'Account updated' : 'Account created');
      refresh();
      close();
    } catch (e) {
      setError(errorMessage(e));
      setBusy(false);
      refresh();
    }
  }
  return (
    <Modal
      open
      onClose={() => {
        if (!busy) close();
      }}
      title={member ? 'Manage @' + username : 'Add family member'}
    >
      <form
        onSubmit={(e) => {
          e.preventDefault();
          void save(false);
        }}
      >
        {error && (
          <p role="alert" className="error-box">
            {error}
          </p>
        )}
        {!member && (
          <div className="field">
            <label htmlFor="member-user">Username</label>
            <input
              className="input"
              autoCapitalize="none"
              autoCorrect="off"
              id="member-user"
              required
              pattern="[a-z0-9_]{3,32}"
              placeholder="dad"
              value={username}
              onChange={(e) => setUsername(e.target.value)}
            />
            <small>3–32 lowercase letters, numbers or underscores</small>
          </div>
        )}
        <div className="field">
          <label htmlFor="member-name">Display name</label>
          <input
            className="input"
            id="member-name"
            maxLength={80}
            value={name}
            onChange={(e) => setName(e.target.value)}
          />
        </div>
        <div className="field">
          <label htmlFor="member-pass">{member ? 'Reset password (optional)' : 'Password'}</label>
          <input
            className="input"
            id="member-pass"
            required={!member}
            type="password"
            autoComplete="new-password"
            value={password}
            onChange={(e) => setPassword(e.target.value)}
          />
          <small>12–72 bytes{member ? ' · Resetting or disabling signs out all devices.' : ''}</small>
        </div>
        <div className="field">
          <label>
            <input type="checkbox" checked={admin} onChange={(e) => setAdmin(e.target.checked)} />{' '}
            Administrator
          </label>
        </div>
        {member && (
          <div className="field">
            <label>
              <input type="checkbox" checked={disabled} onChange={(e) => setDisabled(e.target.checked)} />{' '}
              Disable account
            </label>
          </div>
        )}
        <div className="modal-actions">
          {member && (
            <button type="button" className="btn danger" disabled={busy} onClick={() => void save(true)}>
              Delete
            </button>
          )}
          <button type="button" className="btn" disabled={busy} onClick={close}>
            Cancel
          </button>
          <button className="btn primary" disabled={busy}>
            {member ? 'Save changes' : 'Add member'}
          </button>
        </div>
      </form>
    </Modal>
  );
}
