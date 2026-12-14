import { formatReading, type Reading } from './Sensors';
import { useState, useEffect } from 'react';
import { request, fileSize } from '../api';
import type { Identity } from '../api';
import { View, Modal, useApp, errorMessage } from '../ui';

type Member = NonNullable<Identity['user']> & {
  allowed_apps: string[];
  disabled: boolean;
  created_at: string;
  last_login_at: string | null;
  active_sessions: number;
  item_count: number;
  total_bytes: number;
  local_bytes: number;
};
const path = '/api/v1/admin/users';

function Accounts({ current }: { current: string }) {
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

const tabs = ['Users & Roles', 'App Permissions', 'Network Policy', 'Sensors', 'System & Health'];
const apps = ['botany', 'inventory', 'chores', 'cassetto', 'vitals', 'sensors'];
const base = '/api/v1/admin/';
type Policy = {
  unknown_guest_mode: string;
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
  linked_module?: string;
  linked_location_id?: string;
  sort_order: number;
  enabled: boolean;
};
type Settings = { policy: Policy; rules: Rule[]; sensors: Source[]; connection: Identity };
type Health = {
  build: string;
  connection: Identity;
  postgres: boolean;
  redis: boolean;
  pimix: boolean;
  total?: number;
  free?: number;
  queued: number;
  sync: boolean;
  connected: boolean;
  audit: { actor_username: string; action: string; target: string; created_at: string }[];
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
    if (!tab || tab === 4) return;
    let live = true;
    Promise.all([
      request<Settings>('GET', base + 'settings', 'personal'),
      request<Member[]>('GET', path, 'personal'),
    ]).then(
      ([data, members]) => {
        if (live) {
          set(data);
          list(members);
        }
      },
      (e) => {
        if (live) fail(errorMessage(e));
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
      throw e;
    } finally {
      lock(false);
    }
  };
  return (
    <div className="stack">
      <nav className="choices" aria-label="Admin sections">
        {tabs.map((name, i) => (
          <button
            key={name}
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
      {tab === 0 ? (
        <Accounts current={current} />
      ) : tab === 4 ? (
        <System />
      ) : !settings ? (
        <p>Loading…</p>
      ) : (
        <fieldset className="controls stack" disabled={busy}>
          {tab === 1 ? (
            <Permissions users={users} settings={settings} save={save} />
          ) : tab === 2 ? (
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
function Permissions({ users, settings, save }: { users: Member[]; settings: Settings; save: Save }) {
  const p = settings.policy;
  const row = (
    label: string,
    values: string[],
    change?: (next: string[]) => Promise<void>,
    family = false,
  ) => (
    <tr key={label}>
      <th>{label}</th>
      {apps.map((key) => {
        const privateOnly = family && ['vitals', 'cassetto'].includes(key);
        return (
          <td key={key}>
            <input
              type="checkbox"
              aria-label={label + ' ' + key}
              disabled={!change || privateOnly}
              checked={!change || values.includes(key)}
              onChange={() => change?.(toggle(values, key)).catch(() => {})}
            />
          </td>
        );
      })}
    </tr>
  );
  return (
    <section className="card stack">
      <h2>App permissions</h2>
      <p>
        Changes apply immediately. New member defaults apply when an account is created. Cassetto and Vitals
        require a personal workspace.
      </p>
      <div className="scroll">
        <table>
          <thead>
            <tr>
              <th>Access</th>
              {apps.map((a) => (
                <th key={a}>{a}</th>
              ))}
            </tr>
          </thead>
          <tbody>
            {row(
              'Family LAN',
              p.family_lan_default_apps,
              (v) => save('PUT', 'policy', { ...p, family_lan_default_apps: v }),
              true,
            )}
            {row('New members', p.new_member_default_apps, (v) =>
              save('PUT', 'policy', { ...p, new_member_default_apps: v }),
            )}
            {users.map((u) =>
              row(
                '@' + u.username,
                u.allowed_apps,
                u.is_admin ? undefined : (v) => save('PUT', 'permissions/' + u.id, { allowed_apps: v }),
              ),
            )}
          </tbody>
        </table>
      </div>
    </section>
  );
}
function Connection({ c }: { c: Identity }) {
  return (
    <section className="card stack">
      <h2>Your Current Connection</h2>
      <p>
        {c.client_ip || 'Unknown IP'} · {c.tier} · {c.network_label || 'No matching rule'}
      </p>
      {c.ip_warning ? (
        <p role="alert" className="error-box">
          Client IP missing, inconsistent or on the pod network. Check Traefik forwarding and SNAT. Family LAN
          access is disabled for this connection.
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
        <select className="input" value={value || ''} onChange={(e) => change(e.target.value)}>
          {options.map((o) => (
            <option key={o} value={o}>
              {o || 'None'}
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
      <Connection c={settings.connection} />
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
              {field('kind', 'Match', ['cidr', 'range'])}
              {r.kind === 'cidr' ? (
                field('cidr', 'IPv4 CIDR (192.168.10.0/24)')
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
            {settings.rules.map((rule) => (
              <div className="row" key={rule.id}>
                <span className="grow">
                  {rule.priority} · {rule.label} · {rule.cidr || rule.range_start + ' – ' + rule.range_end} ·{' '}
                  {rule.enabled ? rule.tier : 'Disabled'}
                </span>
                <button className="btn" onClick={() => edit(rule)}>
                  Edit
                </button>
              </div>
            ))}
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
                {x.enabled ? x.visibility : 'Disabled'} · {x.adapter}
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
        {field('room', 'Room')}
        {field('kind', 'Kind', ['temperature', 'humidity', 'light', 'weight', 'soil_moisture', 'custom'])}
        {field('unit', 'Unit')}
        {field('decimals', 'Decimal places')}
        {field('stale_after_sec', 'Stale after (seconds)')}
        {field('sort_order', 'Order')}
        {field('linked_module', 'Linked app', ['', 'botany'])}
        {field('linked_location_id', 'Inventory location ID (optional)')}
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
      <Connection c={h.connection} />
      <section className="card stack">
        <h2>System & Health</h2>
        <div className="choices">
          {Object.entries({ PostgreSQL: h.postgres, Redis: h.redis, 'pi-mix': h.pimix }).map(([k, v]) => (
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
            <strong>{a.actor_username}</strong> · {a.action} · {a.target}
            <br />
            <small>{new Date(a.created_at).toLocaleString()}</small>
          </p>
        ))}
      </section>
    </>
  );
}
