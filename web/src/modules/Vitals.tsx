import { useCallback, useEffect, useState } from 'react';
import type { FormEvent } from 'react';
import { ApiError, formatDate, request, today } from '../api';
import type { Checkin, Exercise, Intensity, Summary, Workout, WorkoutType } from '../api';
import { ErrorBox, LockIcon, Loading, Modal, View, errorMessage, useApp } from '../ui';

const TYPES: WorkoutType[] = ['strength', 'cardio', 'mobility', 'sport', 'walk'];
const INTENSITIES: Intensity[] = ['light', 'moderate', 'hard'];

function num(value: number | null, digits = 1, unit = ''): string {
  return value === null || value === undefined ? '–' : value.toFixed(digits).replace(/\.0+$/, '') + unit;
}

export function LockedVitals() {
  const app = useApp();
  return (
    <section className="card lock-card">
      <div className="lock-icon">
        <LockIcon size={36} />
      </div>
      <h2>Vitals are private</h2>
      <p className="muted" style={{ margin: '8px 0 16px' }}>
        Sleep, hydration, weight and workouts live in your Personal workspace. Sign in to see and log them. Everything else works without an account.
      </p>
      <button className="btn primary" type="button" onClick={app.openSignIn}>
        Sign in
      </button>
    </section>
  );
}

export default function Vitals() {
  const app = useApp();
  if (!app.authenticated) {
    return (
      <View>
        <div className="page-head">
          <h1>Vitals</h1>
        </div>
        <LockedVitals />
      </View>
    );
  }
  return <VitalsBody />;
}

function VitalsBody() {
  const app = useApp();
  const [summary, setSummary] = useState<Summary | null>(null);
  const [checkins, setCheckins] = useState<Checkin[]>([]);
  const [workouts, setWorkouts] = useState<Workout[]>([]);
  const [error, setError] = useState('');
  const [loading, setLoading] = useState(true);
  const [logging, setLogging] = useState(false);
  const [days, setDays] = useState(30);

  const load = useCallback(() => {
    setLoading(true);
    Promise.all([
      request<Summary>('GET', '/api/v1/vitals/summary?days=' + days, 'personal'),
      request<Checkin[]>('GET', '/api/v1/vitals/checkins?limit=14', 'personal'),
      request<Workout[]>('GET', '/api/v1/vitals/workouts?limit=20', 'personal'),
    ]).then(
      (result) => {
        setSummary(result[0]);
        setCheckins(result[1]);
        setWorkouts(result[2]);
        setError('');
        setLoading(false);
      },
      (e: unknown) => {
        setLoading(false);
        if (!(e instanceof ApiError && e.status === 401)) setError(errorMessage(e));
      },
    );
  }, [days]);

  useEffect(load, [load]);

  const removeWorkout = (w: Workout) => {
    if (!window.confirm('Delete "' + w.title + '"?')) return;
    setWorkouts((rows) => rows.filter((r) => r.id !== w.id));
    request('DELETE', '/api/v1/vitals/workouts/' + w.id, 'personal').then(load, (e: Error) => {
      load();
      app.toast(e.message, 'error');
    });
  };

  const todayEntry = checkins.filter((c) => c.entry_date === today())[0];

  return (
    <View>
      <div className="page-head">
        <h1>Vitals</h1>
        <span className="badge" style={{ marginLeft: 10 }}>
          <LockIcon size={11} /> Personal
        </span>
        <div className="spacer" />
        <select className="input" style={{ width: 130 }} aria-label="Summary period" value={days} onChange={(e) => setDays(parseInt(e.target.value, 10))}>
          <option value={7}>Last 7 days</option>
          <option value={30}>Last 30 days</option>
          <option value={90}>Last 90 days</option>
        </select>
        <button className="btn primary" type="button" onClick={() => setLogging(true)}>
          Log today
        </button>
      </div>
      <ErrorBox message={error} onRetry={load} />
      {loading && !summary ? <Loading what="vitals" /> : null}

      <div className="stack">
        {summary ? (
          <section className="card">
            <h2>
              Last {summary.days} days <span className="muted small">{formatDate(summary.from)} – {formatDate(summary.to)}</span>
            </h2>
            <div className="stat-row">
              <div className="stat">
                <div className="value">{num(summary.avg_sleep_hours)}<span className="unit">h</span></div>
                <div className="name">Avg sleep</div>
              </div>
              <div className="stat">
                <div className="value">{num(summary.avg_water_ml, 0)}<span className="unit">ml</span></div>
                <div className="name">Avg water</div>
              </div>
              <div className="stat">
                <div className="value">
                  {summary.weight_delta_kg === null ? '–' : (summary.weight_delta_kg > 0 ? '+' : '') + num(summary.weight_delta_kg)}
                  <span className="unit">kg</span>
                </div>
                <div className="name">Weight change{summary.weight_end_kg !== null ? ' · now ' + num(summary.weight_end_kg) : ''}</div>
              </div>
              <div className="stat">
                <div className="value">{summary.workouts_count}</div>
                <div className="name">Workouts · {summary.workout_minutes} min</div>
              </div>
              <div className="stat">
                <div className="value">{summary.checkins_count}</div>
                <div className="name">Check-ins · {summary.supplements_days} with supplements</div>
              </div>
            </div>
          </section>
        ) : null}

        <div className="cards">
          <section className="card">
            <h2>Daily check-ins</h2>
            {!loading && checkins.length === 0 ? <p className="empty">No check-ins yet.</p> : null}
            <div className="list">
              {checkins.map((c) => (
                <div className="list-item item-enter" key={c.id}>
                  <div className="grow">
                    <div className="strong">{formatDate(c.entry_date)}{c.entry_date === today() ? ' · today' : ''}</div>
                    <div className="small muted">
                      {num(c.sleep_hours, 1, ' h sleep')} · {num(c.water_ml, 0, ' ml')} · {num(c.weight_kg, 1, ' kg')}
                    </div>
                  </div>
                  <span className="badge">Energy {c.energy_level || '–'}</span>
                  <span className="badge">Mood {c.mood || '–'}</span>
                  {c.supplements_taken ? <span className="badge ok">Supps</span> : null}
                </div>
              ))}
            </div>
          </section>

          <section className="card">
            <div className="row" style={{ marginBottom: 6 }}>
              <h2 className="grow">Workouts</h2>
              <WorkoutButton onSaved={load} />
            </div>
            {!loading && workouts.length === 0 ? <p className="empty">No workouts logged.</p> : null}
            <div className="list">
              {workouts.map((w) => (
                <div className="list-item item-enter" key={w.id}>
                  <div className="grow">
                    <div className="strong ellipsis">{w.title}</div>
                    <div className="small muted">
                      {formatDate(w.performed_at)} · {w.duration_min} min · {w.exercises.length} {w.exercises.length === 1 ? 'exercise' : 'exercises'}
                    </div>
                  </div>
                  <span className="badge">{w.workout_type}</span>
                  <span className={'badge ' + (w.intensity === 'hard' ? 'danger' : w.intensity === 'moderate' ? 'warn' : 'ok')}>{w.intensity}</span>
                  <button className="btn sm ghost danger" type="button" aria-label={'Delete ' + w.title} onClick={() => removeWorkout(w)}>
                    ✕
                  </button>
                </div>
              ))}
            </div>
          </section>
        </div>
      </div>

      <CheckinForm
        open={logging}
        existing={todayEntry}
        onClose={() => setLogging(false)}
        onSaved={() => {
          setLogging(false);
          load();
        }}
      />
    </View>
  );
}

function CheckinForm(props: { open: boolean; existing?: Checkin; onClose: () => void; onSaved: () => void }) {
  const app = useApp();
  const [date, setDate] = useState(today());
  const [weight, setWeight] = useState('');
  const [sleep, setSleep] = useState('');
  const [water, setWater] = useState('');
  const [energy, setEnergy] = useState('');
  const [mood, setMood] = useState('');
  const [supplements, setSupplements] = useState(false);
  const [notes, setNotes] = useState('');
  const [busy, setBusy] = useState(false);
  const existing = props.existing;

  useEffect(() => {
    if (!props.open) return;
    setDate(today());
    setWeight(existing && existing.weight_kg !== null ? String(existing.weight_kg) : '');
    setSleep(existing && existing.sleep_hours !== null ? String(existing.sleep_hours) : '');
    setWater(existing && existing.water_ml !== null ? String(existing.water_ml) : '');
    setEnergy(existing && existing.energy_level ? String(existing.energy_level) : '');
    setMood(existing && existing.mood ? String(existing.mood) : '');
    setSupplements(!!existing && existing.supplements_taken);
    setNotes(existing ? existing.notes : '');
  }, [props.open, existing]);

  const optional = (v: string, parse: (s: string) => number) => (v === '' ? null : parse(v));

  const submit = (e: FormEvent) => {
    e.preventDefault();
    setBusy(true);
    request('POST', '/api/v1/vitals/checkins', 'personal', {
      entry_date: date,
      weight_kg: optional(weight, parseFloat),
      sleep_hours: optional(sleep, parseFloat),
      water_ml: optional(water, (s) => parseInt(s, 10)),
      energy_level: optional(energy, (s) => parseInt(s, 10)),
      mood: optional(mood, (s) => parseInt(s, 10)),
      supplements_taken: supplements,
      notes,
    }).then(
      () => {
        setBusy(false);
        props.onSaved();
        app.toast('Check-in saved');
      },
      (err: unknown) => {
        setBusy(false);
        app.toast(errorMessage(err), 'error');
      },
    );
  };

  const scale = (label: string, id: string, value: string, set: (v: string) => void) => (
    <div className="field">
      <label htmlFor={id}>{label}</label>
      <select id={id} className="input" value={value} onChange={(e) => set(e.target.value)}>
        <option value="">–</option>
        {[1, 2, 3, 4, 5].map((n) => (
          <option key={n} value={n}>
            {n}
          </option>
        ))}
      </select>
    </div>
  );

  return (
    <Modal open={props.open} onClose={props.onClose} title={existing ? 'Update today’s check-in' : 'Daily check-in'}>
      <form onSubmit={submit}>
        <div className="form-row">
          <div className="field">
            <label htmlFor="cd">Date</label>
            <input id="cd" className="input" type="date" value={date} max={today()} onChange={(e) => setDate(e.target.value)} />
          </div>
          <div className="field">
            <label htmlFor="cw">Weight (kg)</label>
            <input id="cw" className="input" inputMode="decimal" value={weight} onChange={(e) => setWeight(e.target.value.replace(/[^0-9.]/g, ''))} />
          </div>
        </div>
        <div className="form-row">
          <div className="field">
            <label htmlFor="cs">Sleep (hours)</label>
            <input id="cs" className="input" inputMode="decimal" value={sleep} onChange={(e) => setSleep(e.target.value.replace(/[^0-9.]/g, ''))} />
          </div>
          <div className="field">
            <label htmlFor="cm">Water (ml)</label>
            <input id="cm" className="input" inputMode="numeric" value={water} onChange={(e) => setWater(e.target.value.replace(/[^0-9]/g, ''))} />
          </div>
        </div>
        <div className="form-row">
          {scale('Energy (1–5)', 'ce', energy, setEnergy)}
          {scale('Mood (1–5)', 'co', mood, setMood)}
        </div>
        <div className="field">
          <label>
            <input type="checkbox" checked={supplements} onChange={(e) => setSupplements(e.target.checked)} /> Supplements taken
          </label>
        </div>
        <div className="field">
          <label htmlFor="cn">Notes</label>
          <textarea id="cn" className="input" value={notes} onChange={(e) => setNotes(e.target.value)} />
        </div>
        <div className="modal-actions">
          <button type="button" className="btn" onClick={props.onClose}>
            Cancel
          </button>
          <button className="btn primary" type="submit" disabled={busy}>
            Save
          </button>
        </div>
      </form>
    </Modal>
  );
}

function WorkoutButton({ onSaved }: { onSaved: () => void }) {
  const app = useApp();
  const [open, setOpen] = useState(false);
  const [type, setType] = useState<WorkoutType>('strength');
  const [title, setTitle] = useState('');
  const [duration, setDuration] = useState('45');
  const [intensity, setIntensity] = useState<Intensity>('moderate');
  const [exercises, setExercises] = useState<{ name: string; sets: string; reps: string; weight: string }[]>([]);
  const [busy, setBusy] = useState(false);

  const submit = (e: FormEvent) => {
    e.preventDefault();
    setBusy(true);
    const list: Exercise[] = exercises
      .filter((x) => x.name.trim())
      .map((x) => {
        const out: Exercise = { name: x.name.trim() };
        if (x.sets) out.sets = parseInt(x.sets, 10);
        if (x.reps) out.reps = parseInt(x.reps, 10);
        if (x.weight) out.weight_kg = parseFloat(x.weight);
        return out;
      });
    request('POST', '/api/v1/vitals/workouts', 'personal', {
      workout_type: type,
      title,
      duration_min: parseInt(duration, 10),
      intensity,
      exercises: list,
    }).then(
      () => {
        setBusy(false);
        setOpen(false);
        setTitle('');
        setExercises([]);
        onSaved();
        app.toast('Workout logged');
      },
      (err: unknown) => {
        setBusy(false);
        app.toast(errorMessage(err), 'error');
      },
    );
  };

  const edit = (i: number, patch: Partial<{ name: string; sets: string; reps: string; weight: string }>) =>
    setExercises((rows) => rows.map((r, j) => (j === i ? { ...r, ...patch } : r)));

  return (
    <>
      <button className="btn sm primary" type="button" onClick={() => setOpen(true)}>
        Log workout
      </button>
      <Modal open={open} onClose={() => setOpen(false)} title="Log workout" wide>
        <form onSubmit={submit}>
          <div className="form-row">
            <div className="field">
              <label htmlFor="wt">Title</label>
              <input id="wt" className="input" autoFocus value={title} onChange={(e) => setTitle(e.target.value)} />
            </div>
            <div className="field">
              <label htmlFor="wk">Type</label>
              <select id="wk" className="input" value={type} onChange={(e) => setType(e.target.value as WorkoutType)}>
                {TYPES.map((t) => (
                  <option key={t} value={t}>
                    {t}
                  </option>
                ))}
              </select>
            </div>
          </div>
          <div className="form-row">
            <div className="field">
              <label htmlFor="wd">Duration (min)</label>
              <input id="wd" className="input" inputMode="numeric" value={duration} onChange={(e) => setDuration(e.target.value.replace(/[^0-9]/g, ''))} />
            </div>
            <div className="field">
              <label htmlFor="wi">Intensity</label>
              <select id="wi" className="input" value={intensity} onChange={(e) => setIntensity(e.target.value as Intensity)}>
                {INTENSITIES.map((t) => (
                  <option key={t} value={t}>
                    {t}
                  </option>
                ))}
              </select>
            </div>
          </div>
          <div className="label">Exercises</div>
          {exercises.map((x, i) => (
            <div className="form-row" key={i}>
              <div className="field" style={{ flexBasis: 160 }}>
                <input className="input" placeholder="Name" aria-label="Exercise name" value={x.name} onChange={(e) => edit(i, { name: e.target.value })} />
              </div>
              <div className="field" style={{ flexBasis: 60 }}>
                <input className="input" placeholder="Sets" aria-label="Sets" inputMode="numeric" value={x.sets} onChange={(e) => edit(i, { sets: e.target.value.replace(/[^0-9]/g, '') })} />
              </div>
              <div className="field" style={{ flexBasis: 60 }}>
                <input className="input" placeholder="Reps" aria-label="Reps" inputMode="numeric" value={x.reps} onChange={(e) => edit(i, { reps: e.target.value.replace(/[^0-9]/g, '') })} />
              </div>
              <div className="field" style={{ flexBasis: 70 }}>
                <input className="input" placeholder="kg" aria-label="Weight in kilograms" inputMode="decimal" value={x.weight} onChange={(e) => edit(i, { weight: e.target.value.replace(/[^0-9.]/g, '') })} />
              </div>
            </div>
          ))}
          <div className="field">
            <button type="button" className="btn sm" onClick={() => setExercises(exercises.concat({ name: '', sets: '', reps: '', weight: '' }))}>
              + Add exercise
            </button>
          </div>
          <div className="modal-actions">
            <button type="button" className="btn" onClick={() => setOpen(false)}>
              Cancel
            </button>
            <button className="btn primary" type="submit" disabled={busy || !title.trim() || !parseInt(duration, 10)}>
              Save workout
            </button>
          </div>
        </form>
      </Modal>
    </>
  );
}
