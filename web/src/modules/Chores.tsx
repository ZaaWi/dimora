import { useState } from 'react';
import type { FormEvent } from 'react';
import { dueLabel, request } from '../api';
import type { ChoreCategory, GroceryItem, S, Scope, Task } from '../api';
import { CheckIcon, ErrorBox, Loading, Modal, ScopeBadge, ScopePicker, View, errorMessage, useApp, useScopedList } from '../ui';

const DAY = 24 * 60 * 60 * 1000;
const CATEGORIES: ChoreCategory[] = ['cleaning', 'maintenance', 'craft', 'errand'];

function titleCase(s: string): string {
  return s.charAt(0).toUpperCase() + s.slice(1);
}

export default function Chores() {
  const [tab, setTab] = useState<'tasks' | 'grocery'>('tasks');
  return (
    <View>
      <div className="page-head">
        <h1>Chores</h1>
      </div>
      <div className="tabs" role="tablist">
        <button type="button" className={tab === 'tasks' ? 'active' : ''} onClick={() => setTab('tasks')}>
          Tasks
        </button>
        <button type="button" className={tab === 'grocery' ? 'active' : ''} onClick={() => setTab('grocery')}>
          Grocery list
        </button>
      </div>
      {tab === 'tasks' ? <Tasks /> : <Grocery />}
    </View>
  );
}

function Tasks() {
  const app = useApp();
  const tasks = useScopedList<Task>('/api/v1/chores/tasks?limit=100', app.scopes);
  const [adding, setAdding] = useState(false);

  const complete = (task: S<Task>) => {
    const now = new Date();
    const previous = task;
    const interval = task.interval_days;
    // One-off chores leave the active list; interval chores restart their countdown.
    tasks.setRows((rows) =>
      interval
        ? rows.map((r) => (r.id === task.id && r.__scope === task.__scope ? { ...r, last_completed_at: now.toISOString(), next_due_at: new Date(now.getTime() + interval * DAY).toISOString() } : r))
        : rows.filter((r) => !(r.id === task.id && r.__scope === task.__scope)),
    );
    request<Task>('POST', '/api/v1/chores/tasks/' + task.id + '/complete', task.__scope).then(
      (saved) => {
        if (interval) tasks.setRows((rows) => rows.map((r) => (r.id === task.id && r.__scope === task.__scope ? { ...r, ...saved } : r)));
        app.toast(task.title + ' done');
      },
      (e: Error) => {
        tasks.setRows((rows) => (interval ? rows.map((r) => (r.id === task.id && r.__scope === task.__scope ? previous : r)) : rows.concat(previous)));
        app.toast(e.message, 'error');
      },
    );
  };

  const remove = (task: S<Task>) => {
    if (!window.confirm('Delete "' + task.title + '"?')) return;
    tasks.setRows((rows) => rows.filter((r) => !(r.id === task.id && r.__scope === task.__scope)));
    request('DELETE', '/api/v1/chores/tasks/' + task.id, task.__scope).then(undefined, (e: Error) => {
      tasks.reload();
      app.toast(e.message, 'error');
    });
  };

  const now = Date.now();
  const time = (t: Task) => (t.next_due_at ? new Date(t.next_due_at).getTime() : Infinity);
  const sorted = tasks.rows.slice().sort((a, b) => time(a) - time(b));
  const overdue = sorted.filter((t) => time(t) <= now);
  const upcoming = sorted.filter((t) => time(t) > now);
  const showScope = app.mode === 'all';

  const row = (task: S<Task>) => {
    const label = dueLabel(task.next_due_at);
    return (
      <div className="list-item item-enter" key={task.__scope + task.id}>
        <button className="check" type="button" aria-label={'Complete ' + task.title} onClick={() => complete(task)}>
          <span style={{ opacity: 0 }}>
            <CheckIcon />
          </span>
        </button>
        <div className="grow">
          <div className="strong ellipsis">{task.title}</div>
          <div className="small muted">
            {titleCase(task.category)}
            {task.interval_days ? ' · every ' + task.interval_days + (task.interval_days === 1 ? ' day' : ' days') : ' · one-off'}
          </div>
        </div>
        <ScopeBadge scope={task.__scope} show={showScope} />
        {task.next_due_at ? <span className={'badge ' + (label.overdue ? 'danger' : label.soon ? 'warn' : '')}>{label.text}</span> : null}
        <button className="btn sm ghost danger" type="button" aria-label={'Delete ' + task.title} onClick={() => remove(task)}>
          ✕
        </button>
      </div>
    );
  };

  return (
    <div className="stack">
      <div className="row">
        <div className="grow muted small">Tap the box to mark a chore done. Interval chores restart from the moment you finish.</div>
        <button className="btn primary" type="button" onClick={() => setAdding(true)}>
          Add chore
        </button>
      </div>
      <ErrorBox message={tasks.error} onRetry={tasks.reload} />
      {tasks.loading && tasks.rows.length === 0 ? <Loading what="chores" /> : null}
      {!tasks.loading && !tasks.error && tasks.rows.length === 0 ? <p className="empty">No chores yet.</p> : null}
      {overdue.length ? (
        <section className="card">
          <h2>Overdue</h2>
          <div className="list">{overdue.map(row)}</div>
        </section>
      ) : null}
      {upcoming.length ? (
        <section className="card">
          <h2>Upcoming</h2>
          <div className="list">{upcoming.map(row)}</div>
        </section>
      ) : null}
      <TaskForm
        open={adding}
        onClose={() => setAdding(false)}
        onSaved={() => {
          setAdding(false);
          tasks.reload();
        }}
      />
    </div>
  );
}

function TaskForm(props: { open: boolean; onClose: () => void; onSaved: () => void }) {
  const app = useApp();
  const [scope, setScope] = useState<Scope>(app.createScope);
  const [title, setTitle] = useState('');
  const [category, setCategory] = useState<ChoreCategory>('cleaning');
  const [days, setDays] = useState('');
  const [busy, setBusy] = useState(false);

  const submit = (e: FormEvent) => {
    e.preventDefault();
    setBusy(true);
    const body: { [key: string]: unknown } = { title, category, interval_days: days ? parseInt(days, 10) : null };
    request('POST', '/api/v1/chores/tasks', scope, body).then(
      () => {
        setBusy(false);
        setTitle('');
        setDays('');
        props.onSaved();
        app.toast('Chore added');
      },
      (err: unknown) => {
        setBusy(false);
        app.toast(errorMessage(err), 'error');
      },
    );
  };

  return (
    <Modal open={props.open} onClose={props.onClose} title="Add chore">
      <form onSubmit={submit}>
        <ScopePicker value={scope} onChange={setScope} />
        <div className="field">
          <label htmlFor="ct">Title</label>
          <input id="ct" className="input" autoFocus value={title} onChange={(e) => setTitle(e.target.value)} />
        </div>
        <div className="form-row">
          <div className="field">
            <label htmlFor="cc">Category</label>
            <select id="cc" className="input" value={category} onChange={(e) => setCategory(e.target.value as ChoreCategory)}>
              {CATEGORIES.map((c) => (
                <option key={c} value={c}>
                  {titleCase(c)}
                </option>
              ))}
            </select>
          </div>
          <div className="field">
            <label htmlFor="cd">Repeat every (days)</label>
            <input id="cd" className="input" inputMode="numeric" placeholder="One-off" value={days} onChange={(e) => setDays(e.target.value.replace(/[^0-9]/g, ''))} />
          </div>
        </div>
        <div className="modal-actions">
          <button type="button" className="btn" onClick={props.onClose}>
            Cancel
          </button>
          <button className="btn primary" type="submit" disabled={busy || !title.trim()}>
            Add chore
          </button>
        </div>
      </form>
    </Modal>
  );
}

function Grocery() {
  const app = useApp();
  const items = useScopedList<GroceryItem>('/api/v1/chores/grocery?limit=100', app.scopes);
  const [name, setName] = useState('');
  const [quantity, setQuantity] = useState('1');
  const [scope, setScope] = useState<Scope>(app.createScope);
  const [busy, setBusy] = useState(false);

  const toggle = (item: S<GroceryItem>) => {
    const set = (checked: boolean) => (rows: S<GroceryItem>[]) =>
      rows.map((r) => (r.id === item.id && r.__scope === item.__scope ? { ...r, checked } : r));
    items.setRows(set(!item.checked));
    request('PATCH', '/api/v1/chores/grocery/' + item.id, item.__scope, { checked: !item.checked }).then(undefined, (e: Error) => {
      items.setRows(set(item.checked));
      app.toast(e.message, 'error');
    });
  };

  const remove = (item: S<GroceryItem>) => {
    items.setRows((rows) => rows.filter((r) => !(r.id === item.id && r.__scope === item.__scope)));
    request('DELETE', '/api/v1/chores/grocery/' + item.id, item.__scope).then(undefined, (e: Error) => {
      items.reload();
      app.toast(e.message, 'error');
    });
  };

  const clearChecked = () => {
    const targets = app.scopes.filter((s) => items.rows.some((r) => r.__scope === s && r.checked));
    items.setRows((rows) => rows.filter((r) => !r.checked));
    Promise.all(targets.map((s) => request('POST', '/api/v1/chores/grocery/clear-checked', s))).then(
      () => app.toast('Cleared checked items'),
      (e: Error) => {
        items.reload();
        app.toast(e.message, 'error');
      },
    );
  };

  const add = (e: FormEvent) => {
    e.preventDefault();
    const trimmed = name.trim();
    if (!trimmed) return;
    setBusy(true);
    request<GroceryItem>('POST', '/api/v1/chores/grocery', scope, { name: trimmed, quantity: quantity || '1' }).then(
      (saved) => {
        setBusy(false);
        setName('');
        setQuantity('1');
        items.setRows((rows) => rows.concat({ ...saved, __scope: scope }));
      },
      (err: unknown) => {
        setBusy(false);
        app.toast(errorMessage(err), 'error');
      },
    );
  };

  const open = items.rows.filter((i) => !i.checked);
  const done = items.rows.filter((i) => i.checked);
  const showScope = app.mode === 'all';

  const row = (item: S<GroceryItem>) => (
    <div className="list-item item-enter" key={item.__scope + item.id}>
      <button className={'check' + (item.checked ? ' on' : '')} type="button" role="checkbox" aria-checked={item.checked} aria-label={(item.checked ? 'Uncheck ' : 'Check ') + item.name} onClick={() => toggle(item)}>
        {item.checked ? <CheckIcon /> : null}
      </button>
      <div className="grow">
        <div className={'strong ellipsis' + (item.checked ? ' done' : '')}>{item.name}</div>
        {item.category ? <div className="small muted">{item.category}</div> : null}
      </div>
      <ScopeBadge scope={item.__scope} show={showScope} />
      <span className="badge">×{item.quantity}</span>
      <button className="btn sm ghost danger" type="button" aria-label={'Remove ' + item.name} onClick={() => remove(item)}>
        ✕
      </button>
    </div>
  );

  return (
    <div className="stack">
      <form className="card" onSubmit={add}>
        <div className="row wrap">
          <input className="input grow" style={{ minWidth: 180 }} placeholder="Add an item…" aria-label="Item name" value={name} onChange={(e) => setName(e.target.value)} />
          <input className="input" style={{ width: 80 }} aria-label="Quantity" value={quantity} onChange={(e) => setQuantity(e.target.value)} />
          {app.authenticated ? (
            <select className="input" style={{ width: 130 }} aria-label="Workspace" value={scope} onChange={(e) => setScope(e.target.value as Scope)}>
              <option value="home">Shared</option>
              <option value="personal">Personal</option>
            </select>
          ) : null}
          <button className="btn primary" type="submit" disabled={busy || !name.trim()}>
            Add
          </button>
        </div>
      </form>
      <ErrorBox message={items.error} onRetry={items.reload} />
      {items.loading && items.rows.length === 0 ? <Loading what="grocery list" /> : null}
      {!items.loading && !items.error && items.rows.length === 0 ? <p className="empty">The list is empty.</p> : null}
      {open.length ? (
        <section className="card">
          <h2>To buy ({open.length})</h2>
          <div className="list">{open.map(row)}</div>
        </section>
      ) : null}
      {done.length ? (
        <section className="card">
          <div className="row" style={{ marginBottom: 6 }}>
            <h2 className="grow">In the basket ({done.length})</h2>
            <button className="btn sm" type="button" onClick={clearChecked}>
              Clear checked
            </button>
          </div>
          <div className="list">{done.map(row)}</div>
        </section>
      ) : null}
    </div>
  );
}
