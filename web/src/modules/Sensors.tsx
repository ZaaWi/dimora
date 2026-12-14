import { useEffect, useState } from 'react';
import { request } from '../api';
import type { Scope } from '../api';

export type Reading = {
  id: string;
  label: string;
  room: string;
  unit: string;
  decimals: number;
  ts: number;
  value: number | null;
  status: 'live' | 'stale' | 'offline';
};
type Point = { ts: number; value: number };
const path = '/api/v1/sensors/sources';
export function formatReading(s: Reading) {
  return s.value == null ? '—' : s.value.toFixed(s.decimals) + ' ' + s.unit;
}
function useReadings(url: string, scope: Scope) {
  const [rows, setRows] = useState<Reading[]>();
  const [error, setError] = useState(false);
  useEffect(() => {
    let live = true;
    const load = () =>
      request<Reading[]>('GET', url, scope).then(
        (data) => {
          if (live) {
            setError(false);
            setRows(data);
          }
        },
        () => {
          if (live) {
            setRows([]);
            setError(true);
          }
        },
      );
    load();
    const timer = window.setInterval(load, 30000);
    return () => {
      live = false;
      window.clearInterval(timer);
    };
  }, [url, scope]);
  return { rows, error };
}
export function SensorCards({
  url,
  scope = 'home',
  overview = false,
}: {
  url: string;
  scope?: Scope;
  overview?: boolean;
}) {
  const { rows, error } = useReadings(url, scope);
  if (error) return <p role="alert">Sensor readings unavailable</p>;
  if (!rows?.length) return null;
  return (
    <section className={overview ? 'choices telemetry' : 'cards'} aria-label="Sensor readings">
      {rows.map((s) =>
        overview ? (
          <span key={s.id} className="pill">
            {s.room} · {s.label} · {formatReading(s)} · {s.status}
          </span>
        ) : (
          <Card key={s.id} s={s} scope={scope} />
        ),
      )}
    </section>
  );
}
function Card({ s, scope }: { s: Reading; scope: Scope }) {
  const [open, toggle] = useState(false);
  const [range, setRange] = useState('24h');
  return (
    <article className="card stack">
      <div className="row">
        <h3 className="grow">
          {s.room} · {s.label}
        </h3>
        <span className={'badge ' + (s.status === 'live' ? 'ok' : 'warn')}>{s.status}</span>
      </div>
      <strong className="reading">{formatReading(s)}</strong>
      <p className="muted small">{s.ts ? new Date(s.ts * 1000).toLocaleString() : 'No reading'}</p>
      <button className="btn sm" aria-expanded={open} onClick={() => toggle(!open)}>
        {open ? 'Hide history' : 'Show history'}
      </button>
      {open && (
        <div>
          <div className="choices">
            {['24h', '7d', '30d'].map((r) => (
              <button
                key={r}
                className={'btn sm ' + (r === range ? 'primary' : '')}
                onClick={() => setRange(r)}
              >
                {r}
              </button>
            ))}
          </div>
          <Chart scope={scope} key={range} s={s} range={range} />
        </div>
      )}
    </article>
  );
}
function Chart({ s, range, scope }: { scope: Scope; s: Reading; range: string }) {
  const [points, set] = useState<Point[]>();
  const [error, fail] = useState(false);
  useEffect(() => {
    let live = true;
    request<Point[]>('GET', path + '/' + s.id + '/history?range=' + range, scope).then(
      (p) => {
        if (live) set(p);
      },
      () => {
        if (live) fail(true);
      },
    );
    return () => {
      live = false;
    };
  }, [range, s.id, scope]);
  if (error || !points?.length)
    return (
      <p className="muted small">
        {error ? 'History unavailable' : points ? 'No samples in this period' : 'Loading…'}
      </p>
    );
  const values = points.map((p) => p.value),
    low = Math.min(...values),
    high = Math.max(...values);
  const start = points[0].ts,
    span = points[points.length - 1].ts - start;
  const xy = points.map((p) => [
    span ? 5 + (290 * (p.ts - start)) / span : 150,
    high === low ? 50 : 93 - (86 * (p.value - low)) / (high - low),
  ]);
  const last = xy[xy.length - 1];
  return (
    <>
      <svg
        viewBox="0 0 300 100"
        width="100%"
        role="img"
        aria-label={s.label + ' over ' + range}
        className="spark"
      >
        <path d="M5 7H295 M5 50H295 M5 93H295" stroke="currentColor" opacity=".15" />
        <polyline
          points={xy.map((pair) => pair.join(',')).join(' ')}
          fill="none"
          stroke="currentColor"
          strokeWidth="2"
        />
        <circle cx={last[0]} cy={last[1]} r="4" fill="currentColor" />
      </svg>
      <small>
        Low {low.toFixed(s.decimals)} · High {high.toFixed(s.decimals)} {s.unit}
      </small>
    </>
  );
}
