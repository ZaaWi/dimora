import { dueLabel, request } from '../api';
import type { GroceryItem, Item, PlantSchedule, Summary, Task } from '../api';
import { useEffect, useState } from 'react';
import { LockIcon, Loading, View, useApp, useScopedList } from '../ui';
import { ClimateCard } from './Botany';

const DAY = 24 * 60 * 60 * 1000;

function Tile(props: { title: string; to: string; children: React.ReactNode }) {
  const app = useApp();
  return (
    <section className="card">
      <div className="row" style={{ marginBottom: 8 }}>
        <h2 className="grow">{props.title}</h2>
        <button className="btn sm ghost" type="button" onClick={() => app.go(props.to)}>
          Open ›
        </button>
      </div>
      {props.children}
    </section>
  );
}

export default function Overview() {
  const app = useApp();
  const schedules = useScopedList<PlantSchedule>('/api/v1/botany/schedules?limit=100', app.scopes);
  const tasks = useScopedList<Task>('/api/v1/chores/tasks?limit=100', app.scopes);
  const grocery = useScopedList<GroceryItem>('/api/v1/chores/grocery?limit=100', app.scopes);
  const low = useScopedList<Item>('/api/v1/inventory/items?limit=100&low_stock=true', app.scopes);
  const [summary, setSummary] = useState<Summary | null>(null);

  useEffect(() => {
    if (!app.authenticated) {
      setSummary(null);
      return;
    }
    request<Summary>('GET', '/api/v1/vitals/summary?days=7', 'personal').then(setSummary, () => setSummary(null));
  }, [app.authenticated]);

  const now = Date.now();
  const duePlants = schedules.rows.filter((s) => new Date(s.next_due_at).getTime() <= now + DAY);
  const overdueTasks = tasks.rows.filter((t) => t.next_due_at && new Date(t.next_due_at).getTime() <= now);
  const dueSoonTasks = tasks.rows.filter((t) => t.next_due_at && new Date(t.next_due_at).getTime() > now && new Date(t.next_due_at).getTime() <= now + 3 * DAY);
  const toBuy = grocery.rows.filter((g) => !g.checked);
  const hour = new Date().getHours();
  const greeting = hour < 5 ? 'Good night' : hour < 12 ? 'Good morning' : hour < 18 ? 'Good afternoon' : 'Good evening';

  return (
    <View>
      <div className="page-head">
        <h1>
          {greeting}
          {app.username ? ', ' + app.username : ''}
        </h1>
        <span className="muted" style={{ marginLeft: 10 }}>
          Today at a glance
        </span>
      </div>
      <div className="cards">
        <ClimateCard />

        <Tile title="Plants" to="botany">
          {schedules.loading && schedules.rows.length === 0 ? <Loading what="plants" /> : null}
          {schedules.error ? <p className="muted">Could not load plant schedules.</p> : null}
          {!schedules.loading && !schedules.error && duePlants.length === 0 ? <p className="muted">Nothing needs care in the next 24 hours.</p> : null}
          <div className="list">
            {duePlants.slice(0, 5).map((s) => {
              const label = dueLabel(s.next_due_at);
              return (
                <div className="list-item" key={s.__scope + s.id}>
                  <div className="grow ellipsis">
                    <span className="strong">{s.plant_name}</span> <span className="muted small">· {s.action}</span>
                  </div>
                  <span className={'badge ' + (label.overdue ? 'danger' : 'warn')}>{label.text}</span>
                </div>
              );
            })}
          </div>
        </Tile>

        <Tile title="Chores" to="chores">
          {tasks.loading && tasks.rows.length === 0 ? <Loading what="chores" /> : null}
          {tasks.error ? <p className="muted">Could not load chores.</p> : null}
          {!tasks.loading && !tasks.error && overdueTasks.length + dueSoonTasks.length === 0 ? <p className="muted">No chores due soon.</p> : null}
          <div className="list">
            {overdueTasks.concat(dueSoonTasks).slice(0, 5).map((t) => {
              const label = dueLabel(t.next_due_at);
              return (
                <div className="list-item" key={t.__scope + t.id}>
                  <div className="grow ellipsis strong">{t.title}</div>
                  <span className={'badge ' + (label.overdue ? 'danger' : 'warn')}>{label.text}</span>
                </div>
              );
            })}
          </div>
          <p className="small muted" style={{ marginTop: 8 }}>
            {toBuy.length} {toBuy.length === 1 ? 'item' : 'items'} on the grocery list
          </p>
        </Tile>

        <Tile title="Inventory" to="inventory">
          {low.loading && low.rows.length === 0 ? <Loading what="stock" /> : null}
          {low.error ? <p className="muted">Could not load inventory.</p> : null}
          {!low.loading && !low.error && low.rows.length === 0 ? <p className="muted">Everything is stocked.</p> : null}
          <div className="list">
            {low.rows.slice(0, 5).map((i) => (
              <div className="list-item" key={i.__scope + i.id}>
                <div className="grow ellipsis strong">{i.name}</div>
                <span className="badge warn">{i.quantity} left</span>
              </div>
            ))}
          </div>
        </Tile>

        <Tile title="Cassetto" to="cassetto">
          {app.authenticated ? <p>Back up phone photos, videos and files in your private vault.</p> :
            <button className="btn ghost" onClick={app.openSignIn}><LockIcon /> Sign in to open your vault</button>}
        </Tile>
        <Tile title="Vitals" to="vitals">
          {app.authenticated ? (
            summary ? (
              <div className="stat-row">
                <div className="stat">
                  <div className="value">{summary.workouts_count}</div>
                  <div className="name">Workouts this week</div>
                </div>
                <div className="stat">
                  <div className="value">{summary.avg_sleep_hours === null ? '–' : summary.avg_sleep_hours}</div>
                  <div className="name">Avg sleep (h)</div>
                </div>
              </div>
            ) : (
              <Loading what="vitals" />
            )
          ) : (
            <div className="row">
              <span className="muted">
                <LockIcon />
              </span>
              <span className="grow muted">Private to you.</span>
              <button className="btn sm" type="button" onClick={app.openSignIn}>
                Sign in
              </button>
            </div>
          )}
        </Tile>
      </div>
    </View>
  );
}
