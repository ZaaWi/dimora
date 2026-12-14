import { SensorCards } from './Sensors';
import { useEffect, useMemo, useState } from 'react';
import type { FormEvent } from 'react';
import { request } from '../api';
import type { Item, Location, S, Scope } from '../api';
import { ErrorBox, Loading, Modal, ScopeBadge, ScopePicker, View, errorMessage, useApp, useScopedList } from '../ui';

const PARENT_KINDS: { [kind: string]: string[] } = {
  room: [],
  shelf: ['room'],
  cabinet: ['room'],
  container: ['shelf', 'cabinet'],
  bin: ['shelf', 'cabinet'],
};

function lowStock(item: Item): boolean {
  return item.low_stock_threshold !== null && item.low_stock_threshold !== undefined && item.quantity <= item.low_stock_threshold;
}

export default function Inventory() {
  const app = useApp();
  const [selected, select] = useState('');
  const [query, setQuery] = useState('');
  const [debounced, setDebounced] = useState('');
  const [onlyLow, setOnlyLow] = useState(false);
  const [addingItem, setAddingItem] = useState(false);
  const [addingLocation, setAddingLocation] = useState(false);

  useEffect(() => {
    const timer = window.setTimeout(() => setDebounced(query.trim()), 250);
    return () => window.clearTimeout(timer);
  }, [query]);

  const locations = useScopedList<Location>('/api/v1/inventory/locations?limit=100', app.scopes);
  const location = locations.rows.find((l) => l.id === selected && app.scopes.includes(l.__scope));
  const itemsPath =
    '/api/v1/inventory/items?limit=100' +
    (location ? '&location_id=' + location.id : '') +
    (debounced ? '&q=' + encodeURIComponent(debounced) : '') +
    (onlyLow ? '&low_stock=true' : '');
  const items = useScopedList<Item>(itemsPath, location ? [location.__scope] : app.scopes);
  const names = useMemo(() => {
    const byId: { [key: string]: S<Location> } = {};
    locations.rows.forEach((l) => {
      byId[l.__scope + l.id] = l;
    });
    return (scope: Scope, id: string): string => {
      const parts: string[] = [];
      let cursor: S<Location> | undefined = byId[scope + id];
      let guard = 0;
      while (cursor && guard++ < 6) {
        parts.unshift(cursor.name);
        cursor = cursor.parent_id ? byId[scope + cursor.parent_id] : undefined;
      }
      return parts.join(' › ') || 'Unknown location';
    };
  }, [locations.rows]);

  const adjust = (item: S<Item>, delta: number) => {
    if (item.quantity + delta < 0) return;
    const patch = (n: number) => (rows: S<Item>[]) => rows.map((r) => (r.id === item.id && r.__scope === item.__scope ? { ...r, quantity: n } : r));
    items.setRows(patch(item.quantity + delta));
    request<Item>('PATCH', '/api/v1/inventory/items/' + item.id + '/quantity', item.__scope, { delta }).then(
      (saved) => items.setRows(patch(saved.quantity)),
      (e: Error) => {
        items.setRows(patch(item.quantity));
        app.toast(e.message, 'error');
      },
    );
  };

  const remove = (item: S<Item>) => {
    if (!window.confirm('Delete ' + item.name + '?')) return;
    items.setRows((rows) => rows.filter((r) => !(r.id === item.id && r.__scope === item.__scope)));
    request('DELETE', '/api/v1/inventory/items/' + item.id, item.__scope).then(undefined, (e: Error) => {
      items.reload();
      app.toast(e.message, 'error');
    });
  };

  const showScope = app.mode === 'all';
  const lowCount = items.rows.filter(lowStock).length;

  return (
    <View>
      <div className="page-head">
        <h1>Inventory</h1>
        <div className="spacer" />
        <button className="btn" type="button" onClick={() => setAddingLocation(true)}>
          Add location
        </button>
        <button className="btn primary" type="button" onClick={() => setAddingItem(true)} disabled={locations.rows.length === 0}>
          Add item
        </button>
      </div>

      <div className="stack section">
        <select className="input" aria-label="Location" value={location?.id || ''} onChange={(e) => select(e.target.value)}>
          <option value="">All locations</option>
          {locations.rows.map((l) => (
            <option key={l.id} value={l.id}>
              {names(l.__scope, l.id)}
              {showScope ? (l.__scope === 'home' ? ' · Shared' : ' · Personal') : ''}
            </option>
          ))}
        </select>
        {location ? (
          <SensorCards key={location.id} scope={location.__scope} url={'/api/v1/inventory/locations/' + location.id + '/sensors'} />
        ) : (
          app.scopes.map((scope) => <SensorCards key={scope} scope={scope} overview url="/api/v1/inventory/sensors" />)
        )}
        <div className="card">
          <div className="row wrap">
            <input
              className="input grow"
              style={{ minWidth: 200 }}
              type="search"
              placeholder="Search items…"
              aria-label="Search items"
              value={query}
              onChange={(e) => setQuery(e.target.value)}
            />
            <button className={'btn sm' + (onlyLow ? ' primary' : '')} type="button" onClick={() => setOnlyLow(!onlyLow)}>
              Low stock{lowCount ? ' (' + lowCount + ')' : ''}
            </button>
          </div>
          <ErrorBox
            message={items.error || locations.error}
            onRetry={() => {
              items.reload();
              locations.reload();
            }}
          />
          {items.loading && items.rows.length === 0 ? <Loading what="items" /> : null}
          {!items.loading && !items.error && locations.rows.length === 0 ? (
            <p className="empty">Start by adding a room, then shelves, containers and items.</p>
          ) : null}
          {!items.loading && !items.error && locations.rows.length > 0 && items.rows.length === 0 ? <p className="empty">No items match.</p> : null}
          <div className="list" style={{ marginTop: 8 }}>
            {items.rows.map((item) => (
              <div className="list-item item-enter" key={item.__scope + item.id}>
                <div className="grow">
                  <div className="strong ellipsis">{item.name}</div>
                  <div className="small muted ellipsis">{names(item.__scope, item.location_id)}</div>
                  {item.tags.length ? (
                    <div className="row wrap" style={{ marginTop: 4 }}>
                      {item.tags.map((tag) => (
                        <span className="badge" key={tag}>
                          {tag}
                        </span>
                      ))}
                    </div>
                  ) : null}
                </div>
                <ScopeBadge scope={item.__scope} show={showScope} />
                {lowStock(item) ? <span className="badge warn">Low</span> : null}
                <div className="qty">
                  <button
                    className="btn sm icon-only"
                    type="button"
                    aria-label={'Remove one ' + item.name}
                    disabled={item.quantity <= 0}
                    onClick={() => adjust(item, -1)}
                  >
                    −1
                  </button>
                  <span className="n">{item.quantity}</span>
                  <button className="btn sm icon-only" type="button" aria-label={'Add one ' + item.name} onClick={() => adjust(item, 1)}>
                    +1
                  </button>
                </div>
                <button className="btn sm ghost danger" type="button" aria-label={'Delete ' + item.name} onClick={() => remove(item)}>
                  ✕
                </button>
              </div>
            ))}
          </div>
        </div>
      </div>
      <ItemForm
        open={addingItem}
        locations={locations.rows}
        path={names}
        onClose={() => setAddingItem(false)}
        onSaved={() => {
          setAddingItem(false);
          items.reload();
        }}
      />
      <LocationForm
        open={addingLocation}
        locations={locations.rows}
        path={names}
        onClose={() => setAddingLocation(false)}
        onSaved={() => {
          setAddingLocation(false);
          locations.reload();
        }}
      />
    </View>
  );
}

type PathFn = (scope: Scope, id: string) => string;

function ItemForm(props: { open: boolean; locations: S<Location>[]; path: PathFn; onClose: () => void; onSaved: () => void }) {
  const app = useApp();
  const [scope, setScope] = useState<Scope>(app.createScope);
  const [name, setName] = useState('');
  const [quantity, setQuantity] = useState('1');
  const [threshold, setThreshold] = useState('');
  const [tags, setTags] = useState('');
  const [location, setLocation] = useState('');
  const [busy, setBusy] = useState(false);

  const usable = props.locations.filter((l) => l.__scope === scope);
  useEffect(() => {
    if (props.open) setScope(app.createScope);
  }, [props.open, app.createScope]);
  useEffect(() => {
    if (!usable.some((l) => l.id === location)) setLocation(usable.length ? usable[0].id : '');
  }, [scope, props.locations, location, usable]);

  const submit = (e: FormEvent) => {
    e.preventDefault();
    setBusy(true);
    const body: { [key: string]: unknown } = {
      name,
      location_id: location,
      quantity: parseInt(quantity, 10) || 0,
      tags: tags
        .split(',')
        .map((t) => t.trim())
        .filter(Boolean),
    };
    if (threshold !== '') body.low_stock_threshold = parseInt(threshold, 10);
    request('POST', '/api/v1/inventory/items', scope, body).then(
      () => {
        setBusy(false);
        setName('');
        setTags('');
        props.onSaved();
        app.toast('Item added');
      },
      (err: unknown) => {
        setBusy(false);
        app.toast(errorMessage(err), 'error');
      },
    );
  };

  return (
    <Modal open={props.open} onClose={props.onClose} title="Add item">
      <form onSubmit={submit}>
        <ScopePicker value={scope} onChange={setScope} />
        <div className="field">
          <label htmlFor="in">Name</label>
          <input id="in" className="input" autoFocus value={name} onChange={(e) => setName(e.target.value)} />
        </div>
        <div className="field">
          <label htmlFor="il">Location</label>
          <select id="il" className="input" value={location} onChange={(e) => setLocation(e.target.value)}>
            {usable.map((l) => (
              <option key={l.id} value={l.id}>
                {props.path(l.__scope, l.id)}
              </option>
            ))}
          </select>
          {usable.length === 0 ? <div className="small muted">Add a location in this workspace first.</div> : null}
        </div>
        <div className="form-row">
          <div className="field">
            <label htmlFor="iq">Quantity</label>
            <input
              id="iq"
              className="input"
              inputMode="numeric"
              value={quantity}
              onChange={(e) => setQuantity(e.target.value.replace(/[^0-9]/g, ''))}
            />
          </div>
          <div className="field">
            <label htmlFor="it">Low-stock at or below</label>
            <input
              id="it"
              className="input"
              inputMode="numeric"
              value={threshold}
              onChange={(e) => setThreshold(e.target.value.replace(/[^0-9]/g, ''))}
            />
          </div>
        </div>
        <div className="field">
          <label htmlFor="ig">Tags (comma separated)</label>
          <input id="ig" className="input" value={tags} onChange={(e) => setTags(e.target.value)} />
        </div>
        <div className="modal-actions">
          <button type="button" className="btn" onClick={props.onClose}>
            Cancel
          </button>
          <button className="btn primary" type="submit" disabled={busy || !name.trim() || !location}>
            Add item
          </button>
        </div>
      </form>
    </Modal>
  );
}

function LocationForm(props: { open: boolean; locations: S<Location>[]; path: PathFn; onClose: () => void; onSaved: () => void }) {
  const app = useApp();
  const [scope, setScope] = useState<Scope>(app.createScope);
  const [name, setName] = useState('');
  const [kind, setKind] = useState<Location['kind']>('room');
  const [parent, setParent] = useState('');
  const [busy, setBusy] = useState(false);

  const parents = props.locations.filter((l) => l.__scope === scope && PARENT_KINDS[kind].indexOf(l.kind) >= 0);
  useEffect(() => {
    if (props.open) setScope(app.createScope);
  }, [props.open, app.createScope]);
  useEffect(() => {
    if (kind === 'room') setParent('');
    else if (!parents.some((p) => p.id === parent)) setParent(parents.length ? parents[0].id : '');
  }, [kind, scope, props.locations, parent, parents]);

  const submit = (e: FormEvent) => {
    e.preventDefault();
    setBusy(true);
    const body: { [key: string]: unknown } = { name, kind };
    if (kind !== 'room') body.parent_id = parent;
    request('POST', '/api/v1/inventory/locations', scope, body).then(
      () => {
        setBusy(false);
        setName('');
        props.onSaved();
        app.toast('Location added');
      },
      (err: unknown) => {
        setBusy(false);
        app.toast(errorMessage(err), 'error');
      },
    );
  };

  return (
    <Modal open={props.open} onClose={props.onClose} title="Add location">
      <form onSubmit={submit}>
        <ScopePicker value={scope} onChange={setScope} />
        <div className="form-row">
          <div className="field">
            <label htmlFor="ln">Name</label>
            <input id="ln" className="input" autoFocus value={name} onChange={(e) => setName(e.target.value)} />
          </div>
          <div className="field">
            <label htmlFor="lk">Type</label>
            <select id="lk" className="input" value={kind} onChange={(e) => setKind(e.target.value as Location['kind'])}>
              <option value="room">Room</option>
              <option value="shelf">Shelf</option>
              <option value="cabinet">Cabinet</option>
              <option value="container">Container</option>
              <option value="bin">Bin</option>
            </select>
          </div>
        </div>
        {kind !== 'room' ? (
          <div className="field">
            <label htmlFor="lp">Inside</label>
            <select id="lp" className="input" value={parent} onChange={(e) => setParent(e.target.value)}>
              {parents.map((p) => (
                <option key={p.id} value={p.id}>
                  {props.path(p.__scope, p.id)}
                </option>
              ))}
            </select>
            {parents.length === 0 ? (
              <div className="small muted">
                A {kind} goes inside a {PARENT_KINDS[kind].join(' or ')}; add one first.
              </div>
            ) : null}
          </div>
        ) : null}
        <div className="modal-actions">
          <button type="button" className="btn" onClick={props.onClose}>
            Cancel
          </button>
          <button className="btn primary" type="submit" disabled={busy || !name.trim() || (kind !== 'room' && !parent)}>
            Add location
          </button>
        </div>
      </form>
    </Modal>
  );
}
