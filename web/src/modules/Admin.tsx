import { formatReading, type Reading } from './Sensors';
import { useState, useEffect } from 'react';
import { request, fileSize } from '../api';
import type { Identity } from '../api';
import { Modal, useApp, errorMessage } from '../ui';

type ActiveSession = {
  session_id: string;
  client_ip: string;
  user_agent: string;
  created_at: string | null;
  last_seen_at: string;
  is_current: boolean;
};

type Member = NonNullable<Identity['user']> & {
  allowed_apps: string[];
  disabled: boolean;
  created_at: string;
  last_login_at: string | null;
  active_sessions: number;
  sessions: ActiveSession[];
  item_count: number;
  total_bytes: number;
  local_bytes: number;
};
const path = '/api/v1/admin/users';

function deviceLabel(agent: string) {
  const browsers: [RegExp, string][] = [
    [/Edg(e|A|iOS)?\//, 'Edge'],
    [/OPR\//, 'Opera'],
    [/SamsungBrowser\//, 'Samsung Internet'],
    [/Firefox\/|FxiOS\//, 'Firefox'],
    [/Chrome\/|CriOS\//, 'Chrome'],
    [/Safari\//, 'Safari'],
  ];
  const systems: [RegExp, string][] = [
    [/iPhone|iPad|iPod|Macintosh.*Mobile/, 'iOS'],
    [/Android/, 'Android'],
    [/Windows/, 'Windows'],
    [/CrOS/, 'ChromeOS'],
    [/Mac OS X|Macintosh/, 'macOS'],
    [/Linux/, 'Linux'],
  ];
  const browser = browsers.find(([pattern]) => pattern.test(agent));
  const system = systems.find(([pattern]) => pattern.test(agent));
  return [browser?.[1], system?.[1]].filter(Boolean).join(' · ') || 'Unknown device';
}

function Sessions({ member, save }: { member: Member; save: Save }) {
  async function revoke(session?: ActiveSession) {
    const target = session ? (session.is_current ? 'the current session' : 'this session') : 'all sessions';
    if (!window.confirm('Revoke ' + target + ' for @' + member.username + '?')) return;
    const endpoint = 'users/' + member.id;
    try {
      if (session) await save('DELETE', endpoint + '/sessions/' + session.session_id);
      else await save('PATCH', endpoint, { revoke_sessions: true });
      if (session ? session.is_current : member.sessions.some((s) => s.is_current)) {
        window.location.reload();
      }
    } catch (e) {
      window.alert(errorMessage(e));
    }
  }

  return (
    <div className="member-sessions">
      <h3>Active sessions</h3>
      {!member.sessions.length && <p>No active sessions</p>}
      <div className="session-list">
        {member.sessions.map((s) => (
          <div className="member-session small" key={s.session_id}>
            <strong>{deviceLabel(s.user_agent)}</strong>
            {s.is_current && <span className="pill">Current</span>}
            <div>
              <code className="pill">{s.client_ip || 'Unknown IP'}</code>
            </div>
            <div>Created {s.created_at ? new Date(s.created_at).toLocaleString() : 'Unknown'}</div>
            <div>Last active {new Date(s.last_seen_at).toLocaleString()}</div>
            <button className="btn sm" onClick={() => revoke(s)}>
              Revoke
            </button>
          </div>
        ))}
      </div>
      <button disabled={!member.sessions.length} className="btn sm ghost" onClick={() => revoke()}>
        Sign out all sessions
      </button>
    </div>
  );
}

function Accounts({
  current,
  members,
  refresh,
  save,
  groups,
}: {
  current: string;
  members: Member[];
  refresh: () => void;
  save: Save;
  groups: Group[];
}) {
  const [edit, setEdit] = useState<string | null>();
  const [query, search] = useState('');
  const [index, go] = useState(1);
  const filtered = members.filter((m) =>
    (m.username + ' ' + m.display_name).toLowerCase().includes(query.trim().toLowerCase()),
  );
  const pages = Math.max(1, Math.ceil(filtered.length / 10));
  const page = Math.min(index, pages);
  const active = members.find((m) => m.id === edit);
  return (
    <section className="card">
      <div className="page-head">
        <h2>Users</h2>
        <div className="spacer" />
        <input
          type="search"
          className="input user-search"
          aria-label="Search users"
          placeholder="Search users"
          value={query}
          onChange={(e) => {
            search(e.target.value);
            go(1);
          }}
        />
        <button className="btn primary sm" onClick={() => setEdit(null)}>
          Add user
        </button>
      </div>
      <div className="scroll">
        <table className="users small">
          <thead>
            <tr>
              {['User', 'Role', 'Status', 'Sessions', 'Cassetto Storage', 'Last Sign-In', 'Actions'].map(
                (title) => (
                  <th key={title}>{title}</th>
                ),
              )}
            </tr>
          </thead>
          <tbody>
            {filtered.slice((page - 1) * 10, page * 10).map((m) => (
              <tr key={m.id}>
                <th scope="row">
                  <strong title={m.display_name}>{m.display_name || m.username}</strong>
                  <div className="muted">@{m.username}</div>
                </th>
                <td>{m.is_admin ? 'Admin' : 'Member'}</td>
                <td>
                  <span className="pill">{m.disabled ? 'Disabled' : 'Active'}</span>
                </td>
                <td>{m.active_sessions}</td>
                <td>
                  {fileSize(m.total_bytes)} · {m.item_count} files
                  <div className="muted">{fileSize(m.local_bytes)} local</div>
                </td>
                <td>{m.last_login_at ? new Date(m.last_login_at).toLocaleString() : 'Never'}</td>
                <td>
                  <button className="btn sm" onClick={() => setEdit(m.id)}>
                    Manage
                  </button>
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
      <div className="pager small">
        <button className="btn sm" disabled={page === 1} onClick={() => go(page - 1)}>
          Previous
        </button>
        <span>
          Page {page} of {pages} ({filtered.length} users)
        </span>
        <button className="btn sm" disabled={page === pages} onClick={() => go(page + 1)}>
          Next
        </button>
      </div>
      {(edit === null || active) && (
        <Editor
          member={active || null}
          self={edit === current}
          groups={groups}
          update={save}
          close={() => setEdit(undefined)}
          refresh={refresh}
        />
      )}
    </section>
  );
}

function Editor({
  member,
  close,
  refresh,
  self,
  groups,
  update,
}: {
  member: Member | null;
  close: () => void;
  refresh: () => void;
  self: boolean;
  groups: Group[];
  update: Save;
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
      wide
      open
      onClose={() => {
        if (!busy) close();
      }}
      title={member ? 'Manage @' + username : 'Add user'}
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
              autoComplete="off"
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
        {!member && (
          <div className="field">
            <label htmlFor="member-pass">Password</label>
            <input
              className="input"
              id="member-pass"
              required={!member}
              type="password"
              autoComplete="new-password"
              value={password}
              onChange={(e) => setPassword(e.target.value)}
            />
            <small>12–72 bytes</small>
          </div>
        )}
        <div className="field">
          <label>
            <input
              type="checkbox"
              disabled={self}
              checked={admin}
              onChange={(e) => setAdmin(e.target.checked)}
            />{' '}
            Administrator
          </label>
        </div>
        {member && (
          <div className="field">
            <label>
              <input
                type="checkbox"
                disabled={self}
                checked={disabled}
                onChange={(e) => setDisabled(e.target.checked)}
              />{' '}
              Disabled
            </label>
          </div>
        )}
        <div className="modal-actions">
          {member && !self && (
            <button type="button" className="btn danger" disabled={busy} onClick={() => void save(true)}>
              Delete
            </button>
          )}
          <button type="button" className="btn" disabled={busy} onClick={close}>
            Cancel
          </button>
          <button className="btn primary" disabled={busy}>
            {member ? 'Save changes' : 'Add user'}
          </button>
        </div>
      </form>
      {member && (
        <div className="member-detail stack">
          {self ? (
            <a className="btn sm" href="#/account">
              My account
            </a>
          ) : (
            <form
              onSubmit={(e) => {
                e.preventDefault();
                update('PATCH', 'users/' + member.id, { password }).then(
                  () => setPassword(''),
                  (e) => setError(errorMessage(e)),
                );
              }}
            >
              <h3>Reset password</h3>
              <div className="choices">
                <input
                  aria-label="New password"
                  className="input"
                  type="password"
                  autoComplete="new-password"
                  placeholder="New password · 12–72 bytes"
                  required
                  value={password}
                  onChange={(e) => setPassword(e.target.value)}
                />
                <button className="btn sm">Reset password</button>
              </div>
              <small>Reset signs out all devices.</small>
            </form>
          )}
          <div>
            <h3>Group membership</h3>
            <div className="choices">
              {groups.length === 0 && 'No groups'}
              {groups.map((g) => (
                <label key={g.id}>
                  <input
                    type="checkbox"
                    checked={g.user_ids.includes(member.id)}
                    onChange={() =>
                      update('PUT', 'groups/' + g.id, {
                        name: g.name,
                        description: g.description,
                        user_ids: toggle(g.user_ids, member.id),
                      }).catch((e) => setError(errorMessage(e)))
                    }
                  />{' '}
                  {g.name}
                </label>
              ))}
            </div>
          </div>
          <Sessions member={member} save={update} />
        </div>
      )}
    </Modal>
  );
}

const tabs = ['Users & Groups', 'Network & Guest Access', 'Sensors & Integrations', 'System & Audit Log'];
const apps = ['botany', 'inventory', 'chores', 'cassetto', 'vitals'];
const base = '/api/v1/admin/';
type Policy = {
  unknown_guest_mode: string;
  unknown_guest_apps: string[];
  family_lan_default_apps: string[];
  new_member_default_apps: string[];
};
type Rule = {
  id?: string;
  label: string;
  kind: string;
  cidr: string;
  range_start: string;
  range_end: string;
  tier: string;
  priority: number;
  enabled: boolean;
  notes: string;
};
type Source = {
  id?: string;
  slug: string;
  label: string;
  room: string;
  kind: string;
  adapter: string;
  config: Record<string, string>;
  unit: string;
  decimals: number;
  stale_after_sec: number;
  visibility: string;
  user_ids: string[];
  group_ids: string[];
  linked_module?: string;
  linked_location_id?: string;
  sort_order: number;
  enabled: boolean;
};
type Group = { id?: string; name: string; description: string; user_ids: string[]; allowed_apps: string[] };
type Settings = {
  groups: Group[];
  locations: { id: string; name: string; scope: string }[];
  policy: Policy;
  rules: Rule[];
  sensors: Source[];
  connection: Identity;
};
type Health = {
  build: string;
  connection: Identity;
  postgres: boolean;
  redis?: boolean;
  pimix: boolean;
  total?: number;
  free?: number;
  queued: number;
  sync: boolean;
  connected: boolean;
  audit: { actor_username: string; action: string; detail: string; created_at: string }[];
};
type Save = (method: string, endpoint: string, data?: unknown) => Promise<void>;

export default function Admin({ current }: { current: string }) {
  const [tab, setTab] = useState(0);
  const [version, reload] = useState(0);
  const [settings, set] = useState<Settings>();
  const [users, list] = useState<Member[]>([]);
  const [error, fail] = useState('');
  const [busy, lock] = useState(false);
  const app = useApp();
  useEffect(() => {
    if (tab === 3) return;
    let live = true;
    Promise.all([
      request<Settings>('GET', base + 'settings', 'personal'),
      request<Member[]>('GET', path, 'personal'),
    ]).then(
      ([data, members]) => {
        if (live) {
          set(data);
          list(members);
          lock(false);
        }
      },
      (e) => {
        if (live) {
          fail(errorMessage(e));
          lock(false);
        }
      },
    );
    return () => {
      live = false;
    };
  }, [version, tab]);
  const save: Save = async (method, endpoint, data) => {
    lock(true);
    fail('');
    try {
      await request(method, base + endpoint, 'personal', data);
      app.toast('Changes saved');
      reload((v) => v + 1);
    } catch (e) {
      fail(errorMessage(e));
      lock(false);
      throw e;
    }
  };
  return (
    <div className="stack">
      <nav className="choices" aria-label="Admin sections">
        {tabs.map((name, i) => (
          <button
            key={name}
            disabled={busy}
            aria-pressed={tab === i}
            className={'btn ' + (tab === i ? 'primary' : '')}
            onClick={() => {
              fail('');
              set(undefined);
              setTab(i);
              reload((v) => v + 1);
            }}
          >
            {name}
          </button>
        ))}
      </nav>
      {error && (
        <div role="alert" className="error-box">
          {error}
        </div>
      )}
      {tab === 3 ? (
        <System />
      ) : !settings ? (
        <p>Loading…</p>
      ) : (
        <fieldset className="controls stack" disabled={busy}>
          {tab === 0 ? (
            <>
              <Accounts
                groups={settings.groups}
                current={current}
                members={users}
                refresh={() => reload((v) => v + 1)}
                save={save}
              />
              <Groups users={users} settings={settings} save={save} />
              <Permissions users={users} settings={settings} save={save} />
            </>
          ) : tab === 1 ? (
            <Network settings={settings} save={save} />
          ) : (
            <Sources settings={settings} users={users} save={save} />
          )}
        </fieldset>
      )}
    </div>
  );
}
function toggle(values: string[], v: string) {
  return values.includes(v) ? values.filter((x) => x !== v) : [...values, v];
}
type Management = { users: Member[]; settings: Settings; save: Save };
function Groups({ users, settings, save }: Management) {
  const [draft, edit] = useState<Group>();
  const close = () => edit(undefined);
  return (
    <section className="card stack">
      <div className="page-head">
        <h2>Groups</h2>
        <div className="spacer" />
        {!draft && (
          <button
            className="btn"
            onClick={() => edit({ name: '', description: '', user_ids: [], allowed_apps: [] })}
          >
            Add group
          </button>
        )}
      </div>
      {draft ? (
        <form
          className="stack"
          onSubmit={(e) => {
            e.preventDefault();
            save(draft.id ? 'PUT' : 'POST', 'groups' + (draft.id ? '/' + draft.id : ''), {
              name: draft.name,
              description: draft.description,
              user_ids: draft.user_ids,
            }).then(close, () => {});
          }}
        >
          <Field label="Group name" value={draft.name} change={(name) => edit({ ...draft, name })} />
          <Field
            label="Description"
            value={draft.description}
            change={(description) => edit({ ...draft, description })}
          />
          <h3>Members</h3>
          <div className="choices">
            {users.map((u) => (
              <label key={u.id}>
                <input
                  type="checkbox"
                  checked={draft.user_ids.includes(u.id)}
                  onChange={() => edit({ ...draft, user_ids: toggle(draft.user_ids, u.id) })}
                />{' '}
                @{u.username}
              </label>
            ))}
          </div>
          <Buttons id={draft.id} endpoint="groups" save={save} close={close} />
        </form>
      ) : (
        <div className="group-list">
          {settings.groups.map((g) => (
            <div key={g.id} className="row">
              <div className="grow">
                <strong>{g.name}</strong> · {g.user_ids.length} members
                <p className="small muted">{g.description}</p>
              </div>
              <button className="btn sm" onClick={() => edit(g)}>
                Edit
              </button>
            </div>
          ))}
        </div>
      )}
    </section>
  );
}
function Permissions({ users, settings, save, network = false }: Management & { network?: boolean }) {
  const p = settings.policy;
  const row = (
    label: string,
    values: string[],
    change?: (next: string[]) => Promise<void>,
    inherited: Group[] = [],
  ) => (
    <tr key={label}>
      <th scope="row">{label}</th>
      {apps.map((key) => {
        const from = inherited.filter((g) => g.allowed_apps.includes(key)).map((g) => g.name);
        const restricted =
          network &&
          (['vitals', 'cassetto'].includes(key) ||
            (label === 'Unknown Guests' && p.unknown_guest_mode === 'deny_all'));
        return (
          <td key={key}>
            <input
              type="checkbox"
              aria-label={label + ' ' + key}
              disabled={!change || restricted}
              checked={!change || values.includes(key)}
              onChange={() => change?.(toggle(values, key)).catch(() => {})}
            />
            {from.length > 0 && <div className="small muted">via {from.join(', ')}</div>}
          </td>
        );
      })}
    </tr>
  );
  return (
    <section className="card stack">
      <h2>{network ? 'Network tier app access' : 'Access matrix'}</h2>
      <p className="muted small">
        {network
          ? 'Anonymous clients use the shared workspace. Deny All suspends guest grants. Cassetto and Vitals require sign-in.'
          : 'Checkboxes control direct grants. Group access is additive. Defaults apply only when creating users.'}
      </p>
      <div className="scroll access-matrix">
        <table>
          <thead>
            <tr>
              <th>{network ? 'Tier' : 'Principal'}</th>
              {apps.map((a) => (
                <th key={a}>{title(a)}</th>
              ))}
            </tr>
          </thead>
          <tbody>
            {network ? (
              <>
                {row('Trusted LAN', p.family_lan_default_apps, (v) =>
                  save('PUT', 'policy', { ...p, family_lan_default_apps: v }),
                )}
                {row('Unknown Guests', p.unknown_guest_apps, (v) =>
                  save('PUT', 'policy', { ...p, unknown_guest_apps: v }),
                )}
              </>
            ) : (
              <>
                {row('New users', p.new_member_default_apps, (v) =>
                  save('PUT', 'policy', { ...p, new_member_default_apps: v }),
                )}
                {settings.groups.map((g) =>
                  row('Group · ' + g.name, g.allowed_apps, (v) =>
                    save('PUT', 'groups/' + g.id + '/permissions', { allowed_apps: v }),
                  ),
                )}
                {users.map((u) =>
                  row(
                    '@' + u.username,
                    u.allowed_apps,
                    u.is_admin ? undefined : (v) => save('PUT', 'permissions/' + u.id, { allowed_apps: v }),
                    u.is_admin ? [] : settings.groups.filter((g) => g.user_ids.includes(u.id)),
                  ),
                )}
              </>
            )}
          </tbody>
        </table>
      </div>
    </section>
  );
}
const labels: Record<string, string> = {
  authenticated_member: 'Authenticated member',
  family_lan: 'Trusted LAN',
  unknown_guest: 'Unknown Guest',
  deny_all: 'Deny All',
  login_only: 'Login Required',
  cidr: 'IPv4 CIDR',
  ip: 'Single IPv4 address',
  range: 'IPv4 range',
  admin_only: 'Admin Only',
  specific_users: 'Selected Users & Groups',
  pimix_state: 'pi-mix state',
  pimix_metric: 'pi-mix metric',
  http_json: 'HTTP JSON',
};
function title(key: string) {
  return labels[key] || key.charAt(0).toUpperCase() + key.slice(1).replace(/_/g, ' ');
}
function Connection({ c }: { c: Identity }) {
  return (
    <section className="card stack">
      <h2>Current Connection</h2>
      <p>
        {c.client_ip || 'Unknown IP'} · {title(c.tier)} · {c.network_label || 'No matching rule'}
      </p>
      {c.ip_warning ? (
        <p role="alert" className="error-box">
          Client IP missing, inconsistent or on the pod network. Check Traefik forwarding and SNAT. Trusted
          LAN access is disabled for this connection.
        </p>
      ) : (
        <span className="badge ok">Client IP detected</span>
      )}
    </section>
  );
}
function Field({
  label,
  value,
  change,
  options,
}: {
  label: string;
  value: string | number;
  change: (v: string) => void;
  options?: string[];
}) {
  return (
    <label className="field">
      {label}
      {options ? (
        <select
          className="input"
          aria-label={label}
          value={value || ''}
          onChange={(e) => change(e.target.value)}
        >
          {options.map((o) => (
            <option key={o} value={o}>
              {label === 'Visibility' && o === 'family_lan'
                ? 'Trusted LAN + Members'
                : options[0]?.match(/^(sensor_|dht11)/)
                  ? o
                  : title(o) || 'None'}
            </option>
          ))}
        </select>
      ) : (
        <input
          className="input"
          type={typeof value === 'number' ? 'number' : 'text'}
          value={value ?? ''}
          onChange={(e) => change(e.target.value)}
        />
      )}
    </label>
  );
}
function Buttons({
  id,
  endpoint,
  save,
  close,
}: {
  id?: string;
  endpoint: string;
  save: Save;
  close: () => void;
}) {
  return (
    <div className="choices">
      <button className="btn primary">Save</button>
      <button type="button" className="btn" onClick={close}>
        Cancel
      </button>
      {id && (
        <button
          type="button"
          className="btn danger"
          onClick={() => {
            if (window.confirm('Delete this entry?'))
              save('DELETE', endpoint + '/' + id).then(close, () => {});
          }}
        >
          Delete
        </button>
      )}
    </div>
  );
}
function Network({ settings, save }: { settings: Settings; save: Save }) {
  const [r, edit] = useState<Rule>();
  function move(index: number, delta: number) {
    const ids = settings.rules.map((rule) => rule.id);
    const other = index + delta;
    [ids[index], ids[other]] = [ids[other], ids[index]];
    save('PUT', 'rules/order', { ids }).catch(() => {});
  }
  const [connection, setConnection] = useState(settings.connection);
  useEffect(() => {
    setConnection(settings.connection);
    let live = true;
    const timer = window.setInterval(
      () =>
        request<Settings>('GET', base + 'settings', 'personal').then(
          (data) => {
            if (live) setConnection(data.connection);
          },
          () => {},
        ),
      30000,
    );
    return () => {
      live = false;
      window.clearInterval(timer);
    };
  }, [settings]);
  const p = settings.policy;
  function field(key: keyof Rule, label: string, options?: string[]) {
    if (!r) return null;
    return (
      <Field
        label={label}
        value={r[key] as string | number}
        options={options}
        change={(v) => edit({ ...r, [key]: key === 'priority' ? Number(v) : v })}
      />
    );
  }
  const close = () => edit(undefined);
  return (
    <>
      <Connection c={connection} />
      <Permissions network users={[]} settings={settings} save={save} />
      <section className="card stack">
        <Field
          label="Unknown guest access"
          options={['login_only', 'deny_all']}
          value={p.unknown_guest_mode}
          change={(v) => {
            if (
              v === 'deny_all' &&
              !window.confirm(
                'Block new sign-ins from all unmatched networks, including your own if unmatched?',
              )
            )
              return;
            save('PUT', 'policy', { ...p, unknown_guest_mode: v }).catch(() => {});
          }}
        />
        <h2>IPv4 rules</h2>
        <p className="small muted">
          Lower priority numbers match first. Deny wins ties. Deny rules block anonymous access and sign-in.
        </p>
        {r ? (
          <form
            onSubmit={(e) => {
              e.preventDefault();
              save(r.id ? 'PUT' : 'POST', 'rules' + (r.id ? '/' + r.id : ''), r).then(close, () => {});
            }}
          >
            <div className="cards">
              {field('label', 'Rule name')}
              {field('kind', 'Match', ['cidr', 'range', 'ip'])}
              {r.kind !== 'range' ? (
                field('cidr', r.kind === 'ip' ? 'IPv4 address' : 'IPv4 CIDR')
              ) : (
                <>
                  {field('range_start', 'First IPv4 address')}
                  {field('range_end', 'Last IPv4 address')}
                </>
              )}
              {field('tier', 'Access', ['family_lan', 'deny'])}
              {field('priority', 'Priority')}
              {field('notes', 'Notes')}
            </div>
            <label>
              <input
                type="checkbox"
                checked={r.enabled}
                onChange={() => edit({ ...r, enabled: !r.enabled })}
              />{' '}
              Enabled
            </label>
            <Buttons id={r.id} endpoint="rules" save={save} close={close} />
          </form>
        ) : (
          <>
            <button
              className="btn primary"
              onClick={() =>
                edit({
                  label: '',
                  kind: 'cidr',
                  cidr: '',
                  range_start: '',
                  range_end: '',
                  tier: 'family_lan',
                  enabled: true,
                  notes: '',
                  priority: 100,
                })
              }
            >
              Add rule
            </button>
            <div className="scroll">
              <table>
                <thead>
                  <tr>
                    <th>Priority</th>
                    <th>Rule</th>
                    <th>Match</th>
                    <th>Tier</th>
                    <th>Enabled</th>
                    <th>Actions</th>
                  </tr>
                </thead>
                <tbody>
                  {settings.rules.map((rule, i) => (
                    <tr key={rule.id}>
                      <th>
                        <button
                          className="btn sm"
                          aria-label={'Move ' + rule.label + ' up'}
                          disabled={i === 0}
                          onClick={() => move(i, -1)}
                        >
                          ↑
                        </button>{' '}
                        {rule.priority}{' '}
                        <button
                          className="btn sm"
                          aria-label={'Move ' + rule.label + ' down'}
                          disabled={i === settings.rules.length - 1}
                          onClick={() => move(i, 1)}
                        >
                          ↓
                        </button>
                      </th>
                      <td>{rule.label}</td>
                      <td>{rule.cidr || rule.range_start + ' – ' + rule.range_end}</td>
                      <td>{title(rule.tier)}</td>
                      <td>
                        <input
                          type="checkbox"
                          checked={rule.enabled}
                          aria-label={'Enable ' + rule.label}
                          onChange={() =>
                            save('PUT', 'rules/' + rule.id, { ...rule, enabled: !rule.enabled }).catch(
                              () => {},
                            )
                          }
                        />
                      </td>
                      <td>
                        <button
                          className="btn sm"
                          onClick={() =>
                            edit(
                              rule.cidr?.endsWith('/32')
                                ? { ...rule, kind: 'ip', cidr: rule.cidr.slice(0, -3) }
                                : rule,
                            )
                          }
                        >
                          Edit
                        </button>
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          </>
        )}
      </section>
    </>
  );
}
const configs: Record<string, Record<string, string>> = {
  pimix_state: { field: 'dht11.temp_c' },
  pimix_metric: { metric: 'sensor_weight_kg' },
  http_json: { url: '', field: 'value', timestamp_field: '', history_url: '' },
};
function Sources({ settings, save, users }: { settings: Settings; save: Save; users: Member[] }) {
  const [s, edit] = useState<Source>();
  const [test, result] = useState('');
  const close = () => {
    edit(undefined);
    result('');
  };
  if (!s)
    return (
      <>
        <button
          className="btn primary"
          onClick={() =>
            edit({
              label: '',
              slug: '',
              room: '',
              adapter: 'pimix_state',
              config: configs.pimix_state,
              kind: 'temperature',
              unit: '°C',
              decimals: 1,
              stale_after_sec: 60,
              enabled: true,
              sort_order: 100,
              visibility: 'admin_only',
              user_ids: [],
              group_ids: [],
            })
          }
        >
          Add source
        </button>
        <div className="cards">
          {settings.sensors.map((x) => (
            <article className="card stack" key={x.id}>
              <h2>
                {x.room} · {x.label}
              </h2>
              <p>
                {x.enabled
                  ? x.visibility === 'family_lan'
                    ? 'Trusted LAN + Members'
                    : title(x.visibility)
                  : 'Disabled'}{' '}
                · {title(x.adapter)} · {title(x.linked_module || 'none')}
              </p>
              <button className="btn" onClick={() => edit(x)}>
                Edit
              </button>
            </article>
          ))}
        </div>
      </>
    );
  const field = (key: keyof Source, label: string, options?: string[]) => (
    <Field
      label={label}
      options={options}
      value={s[key] as string | number}
      change={(v) => {
        result('');
        edit({
          ...s,
          [key]: typeof s[key] === 'number' ? Number(v) : v,
          linked_location_id: key === 'linked_module' ? undefined : s.linked_location_id,
          config: key === 'adapter' ? configs[v] : s.config,
        });
      }}
    />
  );
  const config = (key: string, label: string, options?: string[]) => (
    <Field
      label={label}
      value={s.config[key] || ''}
      options={options}
      change={(v) => {
        result('');
        edit({ ...s, config: { ...s.config, [key]: v } });
      }}
    />
  );
  return (
    <form
      className="card stack"
      onSubmit={(e) => {
        e.preventDefault();
        save(s.id ? 'PUT' : 'POST', 'sensors' + (s.id ? '/' + s.id : ''), s).then(close, () => {});
      }}
    >
      <h2>{s.id ? 'Edit source' : 'New source'}</h2>
      <div className="cards">
        {field('slug', 'Slug')}
        {field('label', 'Label')}
        {field('room', 'Zone / room')}
        {field('kind', 'Kind', ['temperature', 'humidity', 'light', 'weight', 'soil_moisture', 'custom'])}
        {field('unit', 'Unit')}
        {field('decimals', 'Decimal places')}
        {field('stale_after_sec', 'Stale after (seconds)')}
        {field('sort_order', 'Order')}
        {field('linked_module', 'Attachment', ['', 'botany', 'inventory'])}
        {s.linked_module === 'inventory' && (
          <label className="field">
            Location
            <select
              className="input"
              required
              value={s.linked_location_id || ''}
              onChange={(e) => edit({ ...s, linked_location_id: e.target.value })}
            >
              <option value="">Select location</option>
              {settings.locations.map((l) => (
                <option key={l.id} value={l.id}>
                  {l.scope === 'home' ? 'Shared' : 'Personal'} · {l.name}
                </option>
              ))}
            </select>
          </label>
        )}
      </div>
      <div className="cards">
        {field('adapter', 'Adapter', Object.keys(configs))}
        {s.adapter === 'http_json' ? (
          <>
            {config('url', 'Reading URL')}
            {config('field', 'Value path')}
            {config('timestamp_field', 'Unix timestamp path (optional)')}
            {config('history_url', 'History URL (optional)')}
          </>
        ) : s.adapter === 'pimix_metric' ? (
          config('metric', 'Metric', [
            'sensor_temp_c',
            'sensor_humidity_pct',
            'sensor_analog',
            'sensor_weight_kg',
          ])
        ) : (
          <Field
            label="State field"
            value={s.config.field}
            options={['dht11.temp_c', 'dht11.humidity_pct', 'ldr.analog']}
            change={(v) => {
              result('');
              edit({ ...s, config: { field: v } });
            }}
          />
        )}
        {field('visibility', 'Visibility', ['admin_only', 'family_lan', 'specific_users'])}
      </div>
      {s.visibility === 'specific_users' && (
        <div className="choices">
          {settings.groups.map((g) => (
            <label key={g.id}>
              <input
                type="checkbox"
                checked={s.group_ids.includes(g.id!)}
                onChange={() => edit({ ...s, group_ids: toggle(s.group_ids, g.id!) })}
              />{' '}
              Group · {g.name}
            </label>
          ))}
          {users
            .filter((u) => !u.is_admin)
            .map((u) => (
              <label key={u.id}>
                <input
                  type="checkbox"
                  checked={s.user_ids.includes(u.id)}
                  onChange={() => edit({ ...s, user_ids: toggle(s.user_ids, u.id) })}
                />
                {u.username}
              </label>
            ))}
        </div>
      )}
      <label>
        <input type="checkbox" checked={s.enabled} onChange={() => edit({ ...s, enabled: !s.enabled })} />{' '}
        Enabled
      </label>
      <div>
        <button
          type="button"
          className="btn"
          onClick={() => {
            result('Testing…');
            request<Reading>('POST', base + 'sensors/test', 'personal', s).then(
              (r) => result(r.status + ' · ' + formatReading(r)),
              (e) => result(errorMessage(e)),
            );
          }}
        >
          Test Reading
        </button>{' '}
        <span role="status">{test}</span>
      </div>
      <Buttons id={s.id} endpoint="sensors" save={save} close={close} />
    </form>
  );
}
function System() {
  const [h, set] = useState<Health>();
  const [error, fail] = useState('');
  useEffect(() => {
    let live = true;
    const load = () =>
      request<Health>('GET', base + 'health', 'personal').then(
        (d) => {
          if (live) {
            set(d);
            fail('');
          }
        },
        (e) => {
          if (live) fail(errorMessage(e));
        },
      );
    load();
    const timer = window.setInterval(load, 30000);
    return () => {
      live = false;
      window.clearInterval(timer);
    };
  }, []);
  if (error || !h) return <p>{error || 'Checking services…'}</p>;
  return (
    <>
      <section className="card stack">
        <h2>System & Health</h2>
        <div className="choices">
          {Object.entries({
            PostgreSQL: h.postgres,
            ...(h.redis === undefined ? {} : { Redis: h.redis }),
            'pi-mix': h.pimix,
          }).map(([k, v]) => (
            <span key={k} className={'badge ' + (v ? 'ok' : 'warn')}>
              {k} · {v ? 'Available' : 'Unavailable'}
            </span>
          ))}
        </div>
        <p>
          Cassetto ·{' '}
          {h.total && h.free != null
            ? fileSize(h.free) + ' free of ' + fileSize(h.total)
            : 'Disk unavailable'}{' '}
          · {h.queued} queued · Sync {h.sync ? 'enabled' : 'off'} · Cloud{' '}
          {h.connected ? 'connected' : 'offline'}
        </p>
        <small>Build {h.build}</small>
      </section>
      <section className="card stack">
        <h2>Audit log</h2>
        {h.audit?.map((a, i) => (
          <p key={i}>
            <strong>{a.actor_username}</strong> · {a.detail || title(a.action.replace('.', ' '))}
            <br />
            <small>{new Date(a.created_at).toLocaleString()}</small>
          </p>
        ))}
      </section>
    </>
  );
}
