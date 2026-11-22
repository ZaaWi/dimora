// Typed API client. It uses XMLHttpRequest instead of fetch so the same code runs on
// iOS 9 Safari, which predates fetch.

export type Scope = 'home' | 'personal';
export type Mode = 'home' | 'personal' | 'all';

export interface Scoped {
  __scope: Scope;
}
export type S<T> = T & Scoped;

const TOKEN_KEY = 'home-keep.token';
let memoryToken: string | undefined;

export function getToken(): string {
  if (memoryToken !== undefined) return memoryToken;
  try {
    return window.localStorage.getItem(TOKEN_KEY) || '';
  } catch (e) {
    return '';
  }
}

export function setToken(token: string): void {
  try {
    if (token) window.localStorage.setItem(TOKEN_KEY, token);
    else window.localStorage.removeItem(TOKEN_KEY);
    memoryToken = undefined;
  } catch (e) {
    /* storage unavailable (private mode): stay signed in for this page only */
    memoryToken = token;
  }
}

export class ApiError extends Error {
  status: number;
  constructor(status: number, message: string) {
    super(message);
    this.status = status;
    // Keep instanceof working after down-levelling to ES5.
    Object.setPrototypeOf(this, ApiError.prototype);
  }
}

type Listener = () => void;
const unauthorizedListeners: Listener[] = [];
export function onUnauthorized(fn: Listener): () => void {
  unauthorizedListeners.push(fn);
  return () => {
    const i = unauthorizedListeners.indexOf(fn);
    if (i >= 0) unauthorizedListeners.splice(i, 1);
  };
}

export function request<T>(method: string, path: string, scope: Scope = 'home', body?: unknown): Promise<T> {
  return new Promise<T>((resolve, reject) => {
    const xhr = new XMLHttpRequest();
    xhr.open(method, path, true);
    xhr.timeout = 15000;
    xhr.setRequestHeader('Accept', 'application/json');
    const token = getToken();
    if (scope === 'personal') {
      if (!token) {
        reject(new ApiError(401, 'Sign in to use your Personal workspace'));
        return;
      }
      xhr.setRequestHeader('Authorization', 'Bearer ' + token);
      xhr.setRequestHeader('X-Workspace', 'personal');
    } else {
      xhr.setRequestHeader('X-Workspace', 'home');
    }
    if (body !== undefined) xhr.setRequestHeader('Content-Type', 'application/json');
    xhr.onload = () => {
      let data: unknown = undefined;
      if (xhr.responseText) {
        try {
          data = JSON.parse(xhr.responseText);
        } catch (e) {
          data = undefined;
        }
      }
      if (xhr.status >= 200 && xhr.status < 300) {
        resolve(data as T);
        return;
      }
      const error = (data as { error?: unknown } | null | undefined)?.error;
      const message = typeof error === 'string' && error ? error : 'Request failed (' + xhr.status + ')';
      if (xhr.status === 401 && scope === 'personal') unauthorizedListeners.slice().forEach((fn) => fn());
      reject(new ApiError(xhr.status, message));
    };
    xhr.onerror = () => reject(new ApiError(0, 'Network error'));
    xhr.ontimeout = () => reject(new ApiError(0, 'The server took too long to respond'));
    xhr.send(body === undefined ? null : JSON.stringify(body));
  });
}

// ---- Domain types -----------------------------------------------------------------

export interface Identity {
  authenticated: boolean;
  mode: Scope;
  personal_enabled: boolean;
  workspace: { id: string; kind: Scope; username?: string };
  user: { id: string; username: string } | null;
}

export interface Session {
  token: string;
  expires_at: string;
  workspace: { id: string; kind: Scope; username?: string };
}

export interface Plant {
  id: string;
  name: string;
  species: string;
  room: string;
  notes: string;
  created_at: string;
}

export interface PlantSchedule {
  id: string;
  plant_id: string;
  plant_name: string;
  action: string;
  interval_days: number;
  next_due_at: string;
  last_completed_at: string | null;
}

export interface Observation {
  id: string;
  plant_id: string;
  kind: string;
  notes: string;
  observed_at: string;
}

export interface Environment {
  dht11: { temp_c: number | null; humidity_pct: number | null; ts: number } | null;
  ldr: { analog: number | null; ts: number } | null;
  mqtt_connected: boolean | null;
  fetched_at: string;
  dht11_stale: boolean;
  ldr_stale: boolean;
  degraded: boolean;
}

export interface Location {
  id: string;
  name: string;
  kind: 'room' | 'shelf' | 'cabinet' | 'container' | 'bin';
  parent_id: string | null;
}

export interface Item {
  id: string;
  name: string;
  description: string;
  location_id: string;
  quantity: number;
  low_stock_threshold: number | null;
  low_stock?: boolean;
  tags: string[];
}

export type ChoreCategory = 'cleaning' | 'maintenance' | 'craft' | 'errand';

export interface Task {
  id: string;
  scope: Scope;
  owner_id: string | null;
  title: string;
  category: ChoreCategory;
  interval_days: number | null;
  last_completed_at: string | null;
  next_due_at: string | null;
  notes: string;
  status: 'active' | 'archived';
  created_at: string;
}

export interface GroceryItem {
  id: string;
  scope: Scope;
  owner_id: string | null;
  name: string;
  quantity: string;
  category: string;
  checked: boolean;
  created_at: string;
}

export interface Checkin {
  id: string;
  entry_date: string;
  weight_kg: number | null;
  sleep_hours: number | null;
  water_ml: number | null;
  energy_level: number | null;
  mood: number | null;
  supplements_taken: boolean;
  notes: string;
}

export interface Exercise {
  name: string;
  sets?: number;
  reps?: number;
  weight_kg?: number;
  distance_km?: number;
}

export type WorkoutType = 'strength' | 'cardio' | 'mobility' | 'sport' | 'walk';
export type Intensity = 'light' | 'moderate' | 'hard';

export interface Workout {
  id: string;
  performed_at: string;
  workout_type: WorkoutType;
  title: string;
  duration_min: number;
  intensity: Intensity;
  exercises: Exercise[];
  notes: string;
}

export interface Summary {
  days: number;
  from: string;
  to: string;
  checkins_count: number;
  avg_sleep_hours: number | null;
  avg_water_ml: number | null;
  avg_energy: number | null;
  avg_mood: number | null;
  supplements_days: number;
  weight_start_kg: number | null;
  weight_end_kg: number | null;
  weight_delta_kg: number | null;
  workouts_count: number;
  workout_minutes: number;
}

// ---- Helpers --------------------------------------------------------------------------

export function scopesFor(mode: Mode, authenticated: boolean): Scope[] {
  if (!authenticated) return ['home'];
  return mode === 'all' ? ['home', 'personal'] : [mode];
}

export function listScoped<T>(path: string, scopes: Scope[]): Promise<S<T>[]> {
  return Promise.all(
    scopes.map((scope) =>
      request<T[]>('GET', path, scope).then((rows) => rows.map((row) => ({ ...(row as object), __scope: scope }) as S<T>)),
    ),
  ).then((groups) => ([] as S<T>[]).concat(...groups));
}

export function pad(n: number): string {
  return n < 10 ? '0' + n : String(n);
}

export function today(): string {
  const d = new Date();
  return d.getFullYear() + '-' + pad(d.getMonth() + 1) + '-' + pad(d.getDate());
}

const DAY = 24 * 60 * 60 * 1000;

export function dueLabel(iso: string | null, now: number = Date.now()): { text: string; overdue: boolean; soon: boolean } {
  if (!iso) return { text: 'No due date', overdue: false, soon: false };
  const diff = new Date(iso).getTime() - now;
  const days = Math.round(Math.abs(diff) / DAY);
  if (diff < 0) {
    if (Math.abs(diff) < DAY) return { text: 'Overdue today', overdue: true, soon: false };
    return { text: 'Overdue ' + days + (days === 1 ? ' day' : ' days'), overdue: true, soon: false };
  }
  if (diff < DAY) return { text: 'Due today', overdue: false, soon: true };
  if (days === 1) return { text: 'Due tomorrow', overdue: false, soon: true };
  return { text: 'Due in ' + days + ' days', overdue: false, soon: days <= 3 };
}

export function formatDate(iso: string): string {
  const d = new Date(iso);
  const months = ['Jan', 'Feb', 'Mar', 'Apr', 'May', 'Jun', 'Jul', 'Aug', 'Sep', 'Oct', 'Nov', 'Dec'];
  return d.getDate() + ' ' + months[d.getMonth()] + ' ' + d.getFullYear();
}
