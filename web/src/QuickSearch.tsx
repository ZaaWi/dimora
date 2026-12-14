import { useEffect, useMemo, useRef, useState } from 'react';
import { listScoped, request } from './api';
import type { GroceryItem, Item, Plant, Scope, Task, Workout } from './api';
import { Modal, useApp } from './ui';

interface Result {
  key: string;
  kind: 'Plant' | 'Item' | 'Chore' | 'Grocery' | 'Workout' | 'Cassetto';
  title: string;
  detail: string;
  route: string;
}

/** Cmd/Ctrl+K: searches plants, storage items, chores and workouts across the active workspaces. */
export default function QuickSearch({
  open,
  onClose,
  allowed,
}: {
  allowed: string[];
  open: boolean;
  onClose: () => void;
}) {
  const app = useApp();
  const can = (key: string) => allowed.indexOf(key) >= 0;
  const [query, setQuery] = useState('');
  const [records, setRecords] = useState<Result[]>([]);
  const [files, setFiles] = useState<Result[]>([]);
  const [loading, setLoading] = useState(false);
  const [active, setActive] = useState(0);
  const input = useRef<HTMLInputElement>(null);
  const scopes = app.scopes.join(',');

  useEffect(() => {
    if (!open) return;
    setQuery('');
    setActive(0);
    let alive = true;
    setLoading(true);
    const list = scopes.split(',') as Scope[];
    const quiet = <T,>(p: Promise<T[]>): Promise<T[]> =>
      p.then(
        (r) => r,
        () => [] as T[],
      );
    Promise.all([
      can('botany') ? quiet(listScoped<Plant>('/api/v1/botany/plants?limit=100', list)) : Promise.resolve([]),
      can('inventory')
        ? quiet(listScoped<Item>('/api/v1/inventory/items?limit=100', list))
        : Promise.resolve([]),
      can('chores') ? quiet(listScoped<Task>('/api/v1/chores/tasks?limit=100', list)) : Promise.resolve([]),
      can('chores')
        ? quiet(listScoped<GroceryItem>('/api/v1/chores/grocery?limit=100', list))
        : Promise.resolve([]),
      can('vitals')
        ? quiet(request<Workout[]>('GET', '/api/v1/vitals/workouts?limit=100', 'personal'))
        : Promise.resolve([] as Workout[]),
    ]).then((groups) => {
      if (!alive) return;
      const all: Result[] = [];
      groups[0].forEach((p) =>
        all.push({
          key: 'p' + p.id,
          kind: 'Plant',
          title: p.name,
          detail: [p.species, p.room].filter(Boolean).join(' · '),
          route: 'botany',
        }),
      );
      groups[1].forEach((i) =>
        all.push({
          key: 'i' + i.id,
          kind: 'Item',
          title: i.name,
          detail: i.quantity + ' in stock' + (i.tags.length ? ' · ' + i.tags.join(', ') : ''),
          route: 'inventory',
        }),
      );
      groups[2].forEach((t) =>
        all.push({ key: 't' + t.id, kind: 'Chore', title: t.title, detail: t.category, route: 'chores' }),
      );
      groups[3].forEach((g) =>
        all.push({
          key: 'g' + g.id,
          kind: 'Grocery',
          title: g.name,
          detail: g.checked ? 'in basket' : 'to buy',
          route: 'chores',
        }),
      );
      (groups[4] as Workout[]).forEach((w) =>
        all.push({
          key: 'w' + w.id,
          kind: 'Workout',
          title: w.title,
          detail: w.workout_type + ' · ' + w.duration_min + ' min',
          route: 'vitals',
        }),
      );
      if (can('cassetto'))
        all.unshift({
          key: 'cassetto',
          kind: 'Cassetto',
          title: 'Cassetto',
          detail: 'Private photos, videos, documents and albums',
          route: 'cassetto',
        });
      setRecords(all);
      setLoading(false);
    });
    const focus = window.setTimeout(() => input.current && input.current.focus(), 40);
    return () => {
      alive = false;
      window.clearTimeout(focus);
    };
  }, [open, scopes, app.authenticated]);

  useEffect(() => {
    setFiles([]);
    if (!open || !can('cassetto') || !query.trim()) return;
    let live = true;
    const timer = window.setTimeout(() => {
      request<{ items: { id: string; original_filename: string; media_kind: string }[] }>(
        'GET',
        '/api/v1/cassetto/items?page_size=10&q=' + encodeURIComponent(query.trim()),
        'personal',
      ).then(
        ({items}) => {
          if (live)
            setFiles(
              items.map((file) => ({
                key: 'c' + file.id,
                title: file.original_filename,
                kind: 'Cassetto',
                detail: file.media_kind,
                route: 'cassetto?item=' + file.id,
              })),
            );
        },
        () => undefined,
      );
    }, 250);
    return () => {
      live = false;
      window.clearTimeout(timer);
    };
  }, [open, app.authenticated, app.username, query]);

  const results = useMemo(() => {
    const words = query.toLowerCase().split(/\s+/).filter(Boolean);
    const hits = records.filter((r) => {
      const hay = (r.title + ' ' + r.detail + ' ' + r.kind).toLowerCase();
      return words.every((w) => hay.indexOf(w) >= 0);
    });
    return (app.authenticated ? files.concat(hits) : hits.filter((r) => r.kind !== 'Cassetto')).slice(0, 30);
  }, [records, query, files, app.authenticated]);

  const choose = (r: Result) => {
    onClose();
    app.go(r.route);
  };

  const onKey = (e: React.KeyboardEvent) => {
    if (e.key === 'ArrowDown') {
      e.preventDefault();
      setActive((i) => Math.min(results.length - 1, i + 1));
    } else if (e.key === 'ArrowUp') {
      e.preventDefault();
      setActive((i) => Math.max(0, i - 1));
    } else if (e.key === 'Enter' && results[active]) {
      e.preventDefault();
      choose(results[active]);
    }
  };

  return (
    <Modal open={open} onClose={onClose} title="Quick search">
      <input
        ref={input}
        className="input"
        type="search"
        placeholder="Search plants, items, chores, workouts…"
        aria-label="Search everything"
        value={query}
        onChange={(e) => {
          setQuery(e.target.value);
          setActive(0);
        }}
        onKeyDown={onKey}
      />
      <div className="results" role="listbox">
        {loading ? <div className="empty">Searching…</div> : null}
        {!loading && results.length === 0 ? (
          <div className="empty">{query ? 'No matches.' : 'Nothing to show yet.'}</div>
        ) : null}
        {results.map((r, i) => (
          <button
            key={r.key}
            type="button"
            role="option"
            aria-selected={i === active}
            className={'result' + (i === active ? ' active' : '')}
            onMouseEnter={() => setActive(i)}
            onClick={() => choose(r)}
          >
            <span className="kind badge">{r.kind}</span>
            <span className="grow">
              <span className="strong ellipsis" style={{ display: 'block' }}>
                {r.title}
              </span>
              {r.detail ? (
                <span className="small muted ellipsis" style={{ display: 'block' }}>
                  {r.detail}
                </span>
              ) : null}
            </span>
          </button>
        ))}
      </div>
    </Modal>
  );
}
