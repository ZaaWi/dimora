import { useEffect, useRef, useState } from 'react';
import { currentUserID, fileSize, request } from '../api';
import { LockIcon, View, errorMessage, useApp } from '../ui';
import './cassetto.css';

const root = '/api/v1/cassetto/';
const tabs = ['All', 'Photos', 'Videos', 'Documents', 'Albums', 'Shared'];
const kinds = ['', 'photo', 'video', 'document'];
interface Item {
  id: string;
  original_filename: string;
  media_kind: string;
  sync_state: string;
  has_thumb: boolean;
  shared_with_home: boolean;
  size_bytes: number;
}
interface Album {
  id: string;
  name: string;
  shared_with_home: boolean;
}
interface Summary {
  total_items: number;
  total_bytes: number;
  queued: number;
  cloud_connected: boolean;
  sync_enabled: boolean;
}
interface Link {
  url: string;
}
const api = <T,>(path: string, method = 'GET', body?: unknown) =>
  request<T>(method, root + path, 'personal', body);
function upload(file: File, userID: string, progress: (percent: number) => void) {
  return new Promise<boolean>((resolve, reject) => {
    const xhr = new XMLHttpRequest();
    xhr.open('POST', root + 'items/upload', true);
    xhr.setRequestHeader('X-User-ID', userID);
    xhr.setRequestHeader('X-Workspace', 'personal');
    xhr.upload.onprogress = (e) => {
      if (e.lengthComputable) progress(Math.round((e.loaded / e.total) * 100));
    };
    xhr.onload = () => {
      try {
        const result = JSON.parse(xhr.responseText);
        if ((xhr.status === 200 || xhr.status === 201) && result.item?.size_bytes === file.size) {
          resolve(result.duplicate);
          return;
        }
        reject(new Error(result.error || 'Unable to verify upload'));
      } catch {
        reject(new Error('Unable to verify upload'));
      }
    };
    xhr.onerror = xhr.onabort = () => reject(new Error('Upload interrupted'));
    const data = new FormData();
    data.append('file', file);
    xhr.send(data);
  });
}
function Offload({ refresh, onBusy }: { refresh: () => void; onBusy: (active: boolean) => void }) {
  const [batch, setBatch] = useState({ count: 0, done: 0, duplicate: 0, name: '', percent: 0, error: '' });
  const busy = batch.done < batch.count && !batch.error;
  const mounted = useRef(true);
  useEffect(() => {
    mounted.current = true;
    return () => {
      mounted.current = false;
    };
  }, []);
  async function start(files: File[]) {
    onBusy(true);
    const userID = currentUserID();
    let duplicate = 0;
    for (let i = 0; i < files.length; i++) {
      if (!mounted.current) return;
      if (currentUserID() !== userID) {
        setBatch((old) => ({ ...old, error: 'Sign-in changed' }));
        onBusy(false);
        return;
      }
      const name = files[i].name;
      const state = { name, count: files.length, done: i, duplicate, percent: 0, error: '' };
      setBatch(state);
      try {
        if (await upload(files[i], userID, (percent) => setBatch({ ...state, percent }))) duplicate++;
        setBatch({ ...state, duplicate, done: i + 1, percent: 100 });
      } catch (e) {
        setBatch({ ...state, error: errorMessage(e) });
        break;
      }
    }
    onBusy(false);
    refresh();
  }
  return (
    <section className="cas-offload">
      <div className="page-head">
        <h1>Cassetto</h1>
        <div className="spacer" />
        <label className="btn primary cas-picker">
          {busy ? 'Saving…' : 'Upload Files'}
          <input
            aria-label="Upload Files"
            type="file"
            multiple
            disabled={!!busy}
            onChange={(e) => {
              const input = e.currentTarget;
              const files = Array.from(input.files || []);
              input.value = '';
              if (files.length) void start(files);
            }}
          />
        </label>
      </div>
      <div
        className="cas-drop"
        onDragOver={(e) => e.preventDefault()}
        onDrop={(e) => {
          e.preventDefault();
          if (!busy && e.dataTransfer.files.length) void start(Array.from(e.dataTransfer.files));
        }}
      >
        {busy ? 'Keep this page open until saving finishes.' : 'Drop photos, videos or documents here'}
      </div>
      <div aria-live="polite">
        {busy && (
          <div className="cas-progress">
            {batch.name} · {batch.percent}%
            <progress aria-label="Current file" max={100} value={batch.percent} />
            {batch.done} of {batch.count} saved
            <progress aria-label="Batch" max={batch.count * 100} value={batch.done * 100 + batch.percent} />
          </div>
        )}
        {batch.duplicate > 0 && <p>{batch.duplicate} already saved · skipped</p>}
        {batch.error ? (
          <p role="alert">
            {batch.name} · {batch.error}. {batch.done} of {batch.count} saved. Keep your files and select them
            again to retry.
          </p>
        ) : (
          batch.count > 0 &&
          !busy && (
            <div className="cas-saved">
              <strong>
                {batch.done} {batch.done === 1 ? 'file' : 'files'} saved in Cassetto.
              </strong>
            </div>
          )
        )}
      </div>
    </section>
  );
}
function Thumb({ item }: { item: Item }) {
  const [url, setUrl] = useState('');
  useEffect(() => {
    let live = true;
    if (item.has_thumb)
      api<Link>('tickets', 'POST', { op: 'thumb', target: item.id }).then(
        (link) => {
          if (live) setUrl(link.url);
        },
        () => {},
      );
    return () => {
      live = false;
    };
  }, [item.id, item.has_thumb]);
  return url ? (
    <img src={url} alt="" onError={() => setUrl('')} />
  ) : (
    <span className="cas-badge">
      {item.media_kind === 'video' ? '▶ ' : ''}
      {item.original_filename.match(/\.([a-z0-9]{1,6})$/i)?.[1] || item.media_kind}
    </span>
  );
}
function Gallery() {
  const app = useApp();
  const [summary, setSummary] = useState<Summary>();
  const [items, setItems] = useState<Item[]>([]);
  const [albums, setAlbums] = useState<Album[]>([]);
  const [album, setAlbum] = useState('');
  const [tab, setTab] = useState('All');
  const [query, setQuery] = useState('');
  const [page, setPage] = useState(0);
  const [selected, select] = useState<string[]>([]);
  const [version, reload] = useState(0);
  const [preview, show] = useState<{ item: Item; url: string }>();
  const [zip, setZip] = useState('');
  const [busy, setBusy] = useState(false);
  const [receipt, clearReceipt] = useState(0);
  const [uploading, setUploading] = useState(false);
  const [error, setError] = useState('');
  const shared = tab === 'Shared';
  const refresh = () => reload((n) => n + 1);
  const reset = () => {
    select([]);
    setZip('');
    setPage(0);
  };
  const report = (e: unknown) => app.toast(errorMessage(e), 'error');
  useEffect(() => {
    let live = true;
    const timer = window.setTimeout(() => {
      Promise.all([
        api<Summary>('summary'),
        api<Album[]>('albums?limit=100'),
        api<Item[]>(
          'items?limit=36&offset=' +
            page * 36 +
            '&scope=' +
            (shared ? 'shared' : 'mine') +
            '&media_kind=' +
            (kinds[tabs.indexOf(tab)] || '') +
            '&album_id=' +
            album +
            '&q=' +
            encodeURIComponent(query),
        ),
      ]).then(
        ([stats, groups, list]) => {
          if (live) {
            setError('');
            setSummary(stats);
            setAlbums(groups);
            setItems(list);
          }
        },
        (e) => {
          if (live) setError(errorMessage(e));
        },
      );
    }, 150);
    return () => {
      live = false;
      window.clearTimeout(timer);
    };
  }, [tab, query, version, page, album, shared]);
  useEffect(() => {
    if (!preview) return;
    const close = (e: KeyboardEvent) => {
      if (e.key === 'Escape') show(undefined);
    };
    document.addEventListener('keydown', close);
    return () => document.removeEventListener('keydown', close);
  }, [preview]);
  useEffect(() => {
    const timer = window.setInterval(refresh, 30000);
    return () => window.clearInterval(timer);
  }, []);
  async function mutate(path: string, method: string, body?: unknown) {
    setBusy(true);
    try {
      if (path === 'items') {
        if (method === 'DELETE') clearReceipt((n) => n + 1);
        for (const id of selected) await api('items/' + id, method, body);
      } else await api(path, method, body);
      reset();
    } catch (e) {
      report(e);
    } finally {
      refresh();
      setBusy(false);
    }
  }
  function download(body: unknown) {
    api<Link>('zip', 'POST', body).then((link) => setZip(link.url), report);
  }
  function open(item: Item) {
    api<Link>('tickets', 'POST', { op: 'stream', target: item.id }).then(
      (link) => show({ item, url: link.url }),
      report,
    );
  }
  useEffect(() => {
    let live = true;
    const follow = () => {
      const match = /^#\/cassetto\?item=([a-f0-9-]{36})$/.exec(window.location.hash);
      if (!match) return;
      api<Item[]>('items?id=' + match[1]).then((list) => {
        if (!live || window.location.hash !== match[0]) return;
        window.history.replaceState(null, '', '#/cassetto');
        if (list.length) open(list[0]);
      }, report);
    };
    follow();
    window.addEventListener('hashchange', follow);
    return () => {
      live = false;
      window.removeEventListener('hashchange', follow);
    };
  }, []);
  const viewing = albums.find((a) => a.id === album);
  return (
    <>
      <Offload
        key={receipt}
        onBusy={setUploading}
        refresh={() => {
          refresh();
          window.setTimeout(refresh, 2500);
        }}
      />
      {summary && (
        <div className="cas-strip">
          <strong>
            {summary.total_items} {summary.total_items === 1 ? 'item' : 'items'}
          </strong>
          <span>· {fileSize(summary.total_bytes)}</span>
          {!!summary.total_items && (
            <span>
              ·{' '}
              {!summary.cloud_connected
                ? 'Saved on server'
                : !summary.queued
                  ? 'Backed up'
                  : !summary.sync_enabled
                    ? 'Cloud backup paused'
                    : summary.queued + ' waiting for backup'}
            </span>
          )}
        </div>
      )}
      <div className="cas-row">
        {tabs.map((t) => (
          <button
            key={t}
            className={'btn ' + (t === tab ? 'primary' : 'ghost')}
            aria-pressed={t === tab}
            onClick={() => {
              reset();
              setTab(t);
              setItems([]);
              setAlbum('');
              setQuery('');
            }}
          >
            {t}
          </button>
        ))}
      </div>
      {error && (
        <p role="alert">
          {error}{' '}
          <button className="btn" onClick={refresh}>
            Retry
          </button>
        </p>
      )}
      {tab === 'Albums' && !album ? (
        <section className="card">
          <h2>Albums</h2>
          <button
            className="btn primary"
            onClick={() => {
              const name = window.prompt('Album name');
              if (name?.trim()) void mutate('albums', 'POST', { name });
            }}
          >
            Create album
          </button>
          {albums.map((a) => (
            <div key={a.id} className="cas-row">
              <button
                className="btn"
                onClick={() => {
                  reset();
                  setAlbum(a.id);
                }}
              >
                {a.name} ›
              </button>
              <button
                className="btn ghost"
                onClick={() => {
                  if (
                    a.shared_with_home ||
                    window.confirm(
                      'Share all current and future files in this album with signed-in household members?',
                    )
                  )
                    void mutate('albums/' + a.id, 'PATCH', { shared_with_home: !a.shared_with_home });
                }}
              >
                {a.shared_with_home ? 'Stop sharing album' : 'Share album'}
              </button>
              <button
                className="btn danger"
                onClick={() => {
                  if (window.confirm('Remove this album? Your files will stay in Cassetto.'))
                    void mutate('albums/' + a.id, 'DELETE');
                }}
              >
                Remove album
              </button>
            </div>
          ))}
        </section>
      ) : (
        <>
          {shared && <h2>Shared with Household</h2>}
          {viewing && (
            <div className="cas-row">
              <button
                className="btn"
                onClick={() => {
                  reset();
                  setAlbum('');
                }}
              >
                ‹ Albums
              </button>
              <h2>{viewing.name}</h2>
              <button className="btn" onClick={() => download({ album_id: album })}>
                Download album ZIP
              </button>
            </div>
          )}
          <input
            className="input"
            type="search"
            aria-label="Search files"
            placeholder="Search filenames"
            value={query}
            onChange={(e) => {
              reset();
              setQuery(e.target.value);
            }}
          />
          {!!selected.length && (
            <fieldset disabled={busy || uploading} className="cas-row cas-tools">
              <legend>{selected.length} selected</legend>
              {!shared && (
                <>
                  <select
                    className="input"
                    aria-label="Move to Album"
                    value=""
                    onChange={(e) => {
                      const group = albums.find((a) => a.id === e.target.value);
                      if (
                        !group?.shared_with_home ||
                        window.confirm('This album is shared with the household. Continue?')
                      )
                        void mutate('items', 'PATCH', { album_id: group?.id || '' });
                    }}
                  >
                    <option disabled value="">
                      Move to Album
                    </option>
                    <option value="-">No album</option>
                    {albums.map((a) => (
                      <option key={a.id} value={a.id}>
                        {a.name}
                        {a.shared_with_home ? ' (shared)' : ''}
                      </option>
                    ))}
                  </select>
                  <button
                    className="btn"
                    onClick={() => {
                      if (window.confirm('Share these files with signed-in household members?'))
                        void mutate('items', 'PATCH', { shared_with_home: true });
                    }}
                  >
                    Share with Household
                  </button>
                  <button
                    className="btn"
                    onClick={() => void mutate('items', 'PATCH', { shared_with_home: false })}
                  >
                    Stop direct sharing
                  </button>
                  <button
                    className="btn danger"
                    onClick={() => {
                      if (
                        window.confirm(
                          'Delete these files from Cassetto? Local originals will be removed. Existing encrypted cloud copies are retained.',
                        )
                      )
                        void mutate('items', 'DELETE');
                    }}
                  >
                    Delete
                  </button>
                </>
              )}
              <button className="btn" onClick={() => download({ item_ids: selected })}>
                Download ZIP
              </button>
              <button className="btn ghost" onClick={reset}>
                Clear
              </button>
            </fieldset>
          )}
          {zip && (
            <a className="btn primary" href={zip} download="cassetto.zip">
              Save ZIP · ready for 10 minutes
            </a>
          )}
          <div className="cas-grid">
            {items.map((item) => {
              const checked = selected.indexOf(item.id) >= 0;
              return (
                <article className={'cas-file' + (checked ? ' checked' : '')} key={item.id}>
                  <button
                    className="cas-thumb"
                    onClick={() => open(item)}
                    aria-label={'Open ' + item.original_filename}
                  >
                    <Thumb item={item} />
                  </button>
                  <label>
                    <input
                      type="checkbox"
                      checked={checked}
                      onChange={() => {
                        setZip('');
                        select(checked ? selected.filter((id) => id !== item.id) : selected.concat(item.id));
                      }}
                    />
                    {item.original_filename}
                  </label>
                  <small>
                    {item.sync_state === 'cloud_only'
                      ? 'Cloud only'
                      : item.sync_state === 'synced'
                        ? 'Server + cloud'
                        : 'On server'}
                    {item.shared_with_home ? ' · Shared' : ''}
                  </small>
                </article>
              );
            })}
          </div>
          {!items.length && !error && (
            <p className="muted">{summary ? 'No files here yet.' : 'Loading files…'}</p>
          )}
          <div className="cas-row">
            {page > 0 && (
              <button
                className="btn"
                onClick={() => {
                  reset();
                  setPage(page - 1);
                }}
              >
                Previous
              </button>
            )}
            {items.length === 36 && (
              <button
                className="btn"
                onClick={() => {
                  reset();
                  setPage(page + 1);
                }}
              >
                Next
              </button>
            )}
          </div>
        </>
      )}
      {preview && (
        <div
          className="cas-preview"
          role="dialog"
          aria-modal="true"
          aria-label={preview.item.original_filename}
        >
          <button className="btn" autoFocus onClick={() => show(undefined)}>
            Close ×
          </button>
          {preview.item.media_kind === 'video' ? (
            <video src={preview.url} controls playsInline />
          ) : preview.item.media_kind === 'photo' ? (
            <img src={preview.url} alt={preview.item.original_filename} />
          ) : null}
          <a href={preview.url} download={preview.item.original_filename}>
            Download {preview.item.original_filename}
          </a>
        </div>
      )}
    </>
  );
}
export default function Cassetto() {
  const app = useApp();
  return (
    <View>
      {!app.authenticated && <h1>Cassetto</h1>}
      {app.authenticated ? (
        <Gallery key={app.username} />
      ) : (
        <section className="card lock-card">
          <LockIcon size={36} />
          <h2>Your private vault</h2>
          <p>Sign in to save files and see what your household has shared.</p>
          <button className="btn primary" onClick={app.openSignIn}>
            Sign in
          </button>
        </section>
      )}
    </View>
  );
}
