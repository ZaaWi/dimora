import { useEffect, useState } from 'react';
import type { FormEvent } from 'react';
import { dueLabel, request } from '../api';
import type { Environment, Plant, PlantSchedule, S, Scope } from '../api';
import { CheckIcon, ErrorBox, Loading, Modal, ScopeBadge, ScopePicker, View, errorMessage, useApp, useScopedList } from '../ui';

const DAY = 24 * 60 * 60 * 1000;

function ldrLabel(analog: number): string {
  // The LDR reports a raw 10-bit reading; show it with a relative bar rather than guessing lux.
  return analog + ' / 1023';
}

export function ClimateCard() {
  const [env, setEnv] = useState<Environment | null>(null);
  const [error, setError] = useState('');

  useEffect(() => {
    let alive = true;
    const load = () =>
      request<Environment>('GET', '/api/v1/botany/environment', 'home').then(
        (e) => {
          if (alive) {
            setEnv(e);
            setError('');
          }
        },
        (e: Error) => {
          if (alive) setError(e.message);
        },
      );
    load();
    const timer = window.setInterval(load, 30000);
    return () => {
      alive = false;
      window.clearInterval(timer);
    };
  }, []);

  const temp = env && env.dht11 ? env.dht11.temp_c : null;
  const humidity = env && env.dht11 ? env.dht11.humidity_pct : null;
  const light = env && env.ldr ? env.ldr.analog : null;

  return (
    <section className="card" aria-label="Room climate">
      <div className="row" style={{ marginBottom: 10 }}>
        <h2 className="grow">Room climate</h2>
        {env && env.degraded ? <span className="badge warn">Last known</span> : null}
        {env && !env.degraded && (env.dht11_stale || env.ldr_stale) ? <span className="badge warn">Sensor stale</span> : null}
      </div>
      {error && !env ? <p className="muted">Room sensors are unavailable right now.</p> : null}
      {!env && !error ? <Loading what="sensors" /> : null}
      {env ? (
        <div className="stat-row">
          <div className="stat">
            <div className="value">
              {temp !== null ? temp.toFixed(1) : '–'}
              <span className="unit">°C</span>
            </div>
            <div className="name">Temperature</div>
          </div>
          <div className="stat">
            <div className="value">
              {humidity !== null ? Math.round(humidity) : '–'}
              <span className="unit">%</span>
            </div>
            <div className="name">Humidity</div>
          </div>
          <div className="stat">
            <div className="value">{light !== null ? light : '–'}</div>
            <div className="name">Light (LDR){light !== null ? ' · ' + ldrLabel(light) : ''}</div>
            {light !== null ? (
              <div className="meter">
                <span style={{ transform: 'scaleX(' + Math.min(1, light / 1023) + ')', WebkitTransform: 'scaleX(' + Math.min(1, light / 1023) + ')' }} />
              </div>
            ) : null}
          </div>
        </div>
      ) : null}
    </section>
  );
}

export default function Botany() {
  const app = useApp();
  const plants = useScopedList<Plant>('/api/v1/botany/plants?limit=100', app.scopes);
  const schedules = useScopedList<PlantSchedule>('/api/v1/botany/schedules?limit=100', app.scopes);
  const [adding, setAdding] = useState(false);
  const [scheduling, setScheduling] = useState<S<Plant> | null>(null);
  const [watered, setWatered] = useState<{ [id: string]: boolean }>({});

  const base = (s: S<{ plant_id: string }>) => '/api/v1/botany/plants/' + s.plant_id + '/schedules/';

  const complete = (s: S<PlantSchedule>) => {
    const now = new Date();
    const next = new Date(now.getTime() + s.interval_days * DAY).toISOString();
    const previous = s;
    schedules.setRows((rows) =>
      rows.map((r) => (r.id === s.id ? { ...r, next_due_at: next, last_completed_at: now.toISOString() } : r)),
    );
    request<PlantSchedule>('POST', base(s) + s.id + '/complete', s.__scope).then(
      (saved) => {
        schedules.setRows((rows) => rows.map((r) => (r.id === s.id ? { ...r, next_due_at: saved.next_due_at, last_completed_at: saved.last_completed_at } : r)));
        app.toast(s.action + ' done for ' + s.plant_name);
      },
      (e: Error) => {
        schedules.setRows((rows) => rows.map((r) => (r.id === s.id ? previous : r)));
        app.toast(e.message, 'error');
      },
    );
  };

  const logWatering = (plant: S<Plant>) => {
    const own = schedules.rows.filter((s) => s.plant_id === plant.id && s.__scope === plant.__scope);
    const watering = own.filter((s) => /water/i.test(s.action))[0];
    if (watering) {
      complete(watering);
      setWatered((w) => ({ ...w, [plant.id]: true }));
      return;
    }
    setWatered((w) => ({ ...w, [plant.id]: true }));
    request('POST', '/api/v1/botany/plants/' + plant.id + '/observations', plant.__scope, { kind: 'watering' }).then(
      () => app.toast('Watering logged for ' + plant.name),
      (e: Error) => {
        setWatered((w) => ({ ...w, [plant.id]: false }));
        app.toast(e.message, 'error');
      },
    );
  };

  const remove = (plant: S<Plant>) => {
    if (!window.confirm('Delete ' + plant.name + ' and its care history?')) return;
    plants.setRows((rows) => rows.filter((r) => !(r.id === plant.id && r.__scope === plant.__scope)));
    request('DELETE', '/api/v1/botany/plants/' + plant.id, plant.__scope).then(
      () => schedules.reload(),
      (e: Error) => {
        plants.reload();
        app.toast(e.message, 'error');
      },
    );
  };

  const horizon = Date.now() + DAY;
  const due = schedules.rows.filter((s) => new Date(s.next_due_at).getTime() <= horizon);
  const showScope = app.mode === 'all';

  return (
    <View>
      <div className="page-head">
        <h1>Botany</h1>
        <div className="spacer" />
        <button className="btn primary" type="button" onClick={() => setAdding(true)}>
          Add plant
        </button>
      </div>

      <div className="stack">
        <ClimateCard />

        <section className="card" aria-label="Due for care">
          <h2>Due for watering &amp; care</h2>
          {schedules.error ? <ErrorBox message={schedules.error} onRetry={schedules.reload} /> : null}
          {schedules.loading && schedules.rows.length === 0 ? <Loading what="schedules" /> : null}
          {!schedules.loading && !schedules.error && due.length === 0 ? <p className="empty">Nothing is due in the next 24 hours.</p> : null}
          <div className="list">
            {due.map((s) => {
              const label = dueLabel(s.next_due_at);
              return (
                <div className="list-item item-enter" key={s.__scope + s.id}>
                  <div className="grow">
                    <div className="strong ellipsis">{s.plant_name}</div>
                    <div className="small muted">
                      {s.action} · every {s.interval_days} {s.interval_days === 1 ? 'day' : 'days'}
                    </div>
                  </div>
                  <ScopeBadge scope={s.__scope} show={showScope} />
                  <span className={'badge ' + (label.overdue ? 'danger' : 'warn')}>{label.text}</span>
                  <button className="btn sm primary" type="button" onClick={() => complete(s)}>
                    Done
                  </button>
                </div>
              );
            })}
          </div>
        </section>

        <section>
          <h2 style={{ marginBottom: 10 }}>Plants</h2>
          {plants.error ? <ErrorBox message={plants.error} onRetry={plants.reload} /> : null}
          {plants.loading && plants.rows.length === 0 ? <Loading what="plants" /> : null}
          {!plants.loading && !plants.error && plants.rows.length === 0 ? <p className="empty">No plants yet. Add your first one.</p> : null}
          <div className="cards">
            {plants.rows.map((plant) => {
              const own = schedules.rows.filter((s) => s.plant_id === plant.id && s.__scope === plant.__scope);
              return (
                <article className="card item-enter" key={plant.__scope + plant.id}>
                  <div className="row top">
                    <div className="grow">
                      <h3 className="ellipsis">{plant.name}</h3>
                      <div className="small muted ellipsis">{[plant.species, plant.room].filter(Boolean).join(' · ') || 'No details'}</div>
                    </div>
                    <ScopeBadge scope={plant.__scope} show={showScope} />
                  </div>
                  <div className="list" style={{ margin: '8px 0' }}>
                    {own.map((s) => {
                      const label = dueLabel(s.next_due_at);
                      return (
                        <div className="list-item" key={s.id}>
                          <div className="grow small">
                            <span className="strong">{s.action}</span> · every {s.interval_days}d
                          </div>
                          <span className={'badge ' + (label.overdue ? 'danger' : label.soon ? 'warn' : '')}>{label.text}</span>
                        </div>
                      );
                    })}
                    {own.length === 0 ? <div className="small muted">No care schedule yet.</div> : null}
                  </div>
                  <div className="row wrap">
                    <button className="btn sm primary" type="button" onClick={() => logWatering(plant)}>
                      {watered[plant.id] ? (
                        <>
                          <CheckIcon />
                          <span style={{ marginLeft: 6 }}>Watered</span>
                        </>
                      ) : (
                        'Log watering'
                      )}
                    </button>
                    <button className="btn sm" type="button" onClick={() => setScheduling(plant)}>
                      Add schedule
                    </button>
                    <button className="btn sm ghost danger" type="button" onClick={() => remove(plant)}>
                      Delete
                    </button>
                  </div>
                </article>
              );
            })}
          </div>
        </section>
      </div>

      <PlantForm
        open={adding}
        onClose={() => setAdding(false)}
        onSaved={() => {
          setAdding(false);
          plants.reload();
          schedules.reload();
        }}
      />
      <ScheduleForm
        plant={scheduling}
        onClose={() => setScheduling(null)}
        onSaved={() => {
          setScheduling(null);
          schedules.reload();
        }}
      />
    </View>
  );
}

function PlantForm(props: { open: boolean; onClose: () => void; onSaved: () => void }) {
  const app = useApp();
  const [name, setName] = useState('');
  const [species, setSpecies] = useState('');
  const [room, setRoom] = useState('');
  const [days, setDays] = useState('7');
  const [scope, setScope] = useState<Scope>(app.createScope);
  const [busy, setBusy] = useState(false);

  useEffect(() => {
    if (props.open) setScope(app.createScope);
  }, [props.open, app.createScope]);

  const submit = (e: FormEvent) => {
    e.preventDefault();
    setBusy(true);
    const interval = parseInt(days, 10);
    request<Plant>('POST', '/api/v1/botany/plants', scope, { name, species, room }).then(
      (plant) => {
        if (!interval) return undefined;
        return request('POST', '/api/v1/botany/plants/' + plant.id + '/schedules', scope, {
          action: 'Watering',
          interval_days: interval,
          next_due_at: new Date(Date.now() + interval * DAY).toISOString(),
        });
      },
    ).then(
      () => {
        setBusy(false);
        setName('');
        setSpecies('');
        setRoom('');
        props.onSaved();
        app.toast('Plant added');
      },
      (err: unknown) => {
        setBusy(false);
        app.toast(errorMessage(err), 'error');
      },
    );
  };

  return (
    <Modal open={props.open} onClose={props.onClose} title="Add plant">
      <form onSubmit={submit}>
        <ScopePicker value={scope} onChange={setScope} />
        <div className="field">
          <label htmlFor="pn">Name</label>
          <input id="pn" className="input" autoFocus value={name} onChange={(e) => setName(e.target.value)} />
        </div>
        <div className="form-row">
          <div className="field">
            <label htmlFor="ps">Species</label>
            <input id="ps" className="input" value={species} onChange={(e) => setSpecies(e.target.value)} />
          </div>
          <div className="field">
            <label htmlFor="pr">Room</label>
            <input id="pr" className="input" value={room} onChange={(e) => setRoom(e.target.value)} />
          </div>
        </div>
        <div className="field">
          <label htmlFor="pd">Water every (days, blank for no schedule)</label>
          <input id="pd" className="input" inputMode="numeric" value={days} onChange={(e) => setDays(e.target.value.replace(/[^0-9]/g, ''))} />
        </div>
        <div className="modal-actions">
          <button type="button" className="btn" onClick={props.onClose}>
            Cancel
          </button>
          <button className="btn primary" type="submit" disabled={busy || !name.trim()}>
            Add plant
          </button>
        </div>
      </form>
    </Modal>
  );
}

function ScheduleForm(props: { plant: S<Plant> | null; onClose: () => void; onSaved: () => void }) {
  const app = useApp();
  const [action, setAction] = useState('Watering');
  const [days, setDays] = useState('7');
  const [busy, setBusy] = useState(false);
  const plant = props.plant;

  const submit = (e: FormEvent) => {
    e.preventDefault();
    if (!plant) return;
    const interval = parseInt(days, 10);
    setBusy(true);
    request('POST', '/api/v1/botany/plants/' + plant.id + '/schedules', plant.__scope, {
      action: action.trim(),
      interval_days: interval,
      next_due_at: new Date(Date.now() + interval * DAY).toISOString(),
    }).then(
      () => {
        setBusy(false);
        props.onSaved();
        app.toast('Schedule added');
      },
      (err: unknown) => {
        setBusy(false);
        app.toast(errorMessage(err), 'error');
      },
    );
  };

  return (
    <Modal open={!!plant} onClose={props.onClose} title={plant ? 'Care schedule for ' + plant.name : 'Care schedule'}>
      <form onSubmit={submit}>
        <div className="form-row">
          <div className="field">
            <label htmlFor="sa">Action</label>
            <select id="sa" className="input" value={action} onChange={(e) => setAction(e.target.value)}>
              <option>Watering</option>
              <option>Fertilizing</option>
              <option>Misting</option>
              <option>Repotting</option>
              <option>Pruning</option>
            </select>
          </div>
          <div className="field">
            <label htmlFor="si">Every (days)</label>
            <input id="si" className="input" inputMode="numeric" value={days} onChange={(e) => setDays(e.target.value.replace(/[^0-9]/g, ''))} />
          </div>
        </div>
        <div className="modal-actions">
          <button type="button" className="btn" onClick={props.onClose}>
            Cancel
          </button>
          <button className="btn primary" type="submit" disabled={busy || !parseInt(days, 10)}>
            Add schedule
          </button>
        </div>
      </form>
    </Modal>
  );
}
