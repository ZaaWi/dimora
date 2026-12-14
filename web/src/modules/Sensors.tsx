import { useEffect, useState } from 'react';
import { request } from '../api';
import { View } from '../ui';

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
function useReadings(url: string) {
  const [rows, setRows] = useState<Reading[]>();
  const [error, setError] = useState(false);
  useEffect(() => {
    let live = true;
    const load = () =>
      request<Reading[]>('GET', url).then(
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
  }, [url]);
  return { rows, error };
}
export function ClimateCard() {
  const { rows } = useReadings('/api/v1/botany/environment');
  return rows?.length ? (
    <section className="card">
      <h2>Garden climate</h2>
      <div className="stat-row">
        {rows.map((s) => (
          <div key={s.id} className="stat">
            <div className="value">{formatReading(s)}</div>
            <div className="name">
              {s.room} · {s.label} · {s.status}
            </div>
          </div>
        ))}
      </div>
    </section>
  ) : null;
}
export default function Sensors() {
  const { rows, error } = useReadings(path);
  const rooms = Array.from(new Set(rows?.map((s) => s.room)));
  return (
    <View>
      <h1>Room sensors</h1>
      {error ? (
        <p role="alert">Couldn’t load sensors.</p>
      ) : !rows ? (
        <p>Loading readings…</p>
      ) : !rooms.length ? (
        <p>No sensors are available.</p>
      ) : (
        rooms.map((room) => (
          <section className="section" key={room}>
            <h2>{room}</h2>
            <div className="cards">
              {rows
                .filter((s) => s.room === room)
                .map((s) => (
                  <Card key={s.id} s={s} />
                ))}
            </div>
          </section>
        ))
      )}
    </View>
  );
}
function Card({ s }: { s: Reading }) {
  const [open, toggle] = useState(false);
  const [range, setRange] = useState('24h');
  return (
    <article className="card stack">
      <div className="row">
        <h3 className="grow">{s.label}</h3>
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
          <Chart key={range} s={s} range={range} />
        </div>
      )}
    </article>
  );
}
function Chart({ s, range }: { s: Reading; range: string }) {
  const [points, set] = useState<Point[]>();
  const [error, fail] = useState(false);
  useEffect(() => {
    let live = true;
    request<Point[]>('GET', path + '/' + s.id + '/history?range=' + range).then(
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
  }, [range, s.id]);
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
