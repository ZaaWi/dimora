import { useEffect, useRef, useState } from 'react';
import { currentUserID, fileSize, request } from '../api';
import { LockIcon, Modal, View, errorMessage, useApp } from '../ui';
import './cassetto.css';

const root = '/api/v1/cassetto/';
const tabs = ['All', 'Photos', 'Videos', 'Documents', 'Albums'];
const kinds = ['', 'photo', 'video', 'document'];
interface Item {
  id: string;
  original_filename: string;
  media_kind: string;
  mime_type: string;
  sync_state: string;
  tags: string[];
  note: string;
  on_server: boolean;
  has_thumb: boolean;

  size_bytes: number;
}
interface Album {
  id: string;
  name: string;
}
interface Summary {
  total_items: number;
  total_bytes: number;
  queued_items: number;
  queued_bytes: number;
  local_items: number;
  local_bytes: number;
  cloud_items: number;
  cloud_bytes: number;
  staging_available_bytes: number;
  staging_used_bytes: number;
  hot_cache_cap_bytes: number;
  tags: { tag: string; count: number }[];
  cloud_connected: boolean;
  sync_enabled: boolean;
}
interface Link {
  url: string;
}
const api = <T,>(path: string, method = 'GET', body?: unknown) =>
  request<T>(method, root + path, 'personal', body);
function upload(file: File, tags: string, note: string, userID: string, progress: (percent: number) => void) {
  return new Promise<boolean>((resolve, reject) => {
    const xhr = new XMLHttpRequest();
    xhr.open('POST', root + 'upload', true);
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
    data.append('tags', splitTags(tags).join(','));
    data.append('note', note);
    data.append('file', file);
    xhr.send(data);
  });
}
function Offload({ refresh, onBusy }: { refresh: () => void; onBusy: (active: boolean) => void }) {
  const [extra, expand] = useState(false);
  const [tags, setTags] = useState('');
  const [note, setNote] = useState('');
  const [batch, setBatch] = useState({ count: 0, done: 0, duplicate: 0, name: '', percent: 0, error: '' });
  const [checking, setChecking] = useState(false);
  const [notice, setNotice] = useState('');
  const busy = checking || (batch.done < batch.count && !batch.error);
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
    setChecking(true);
    setNotice('');
    setBatch({ count: 0, done: 0, duplicate: 0, name: '', percent: 0, error: '' });
    try {
      const selected = files.reduce((n, f) => n + f.size, 0);
      const { staging_available_bytes: available } = await api<Summary>('summary');
      if (!Number.isFinite(available)) throw new Error();
      if (selected > available) {
        const size = (n: number) => fileSize(n) + (n >= 1000 ? ' (' + n.toLocaleString() + ' bytes)' : '');
        setNotice(
          size(selected) +
            ' selected · ' +
            size(available) +
            ' available before next sync. Choose fewer files or try again after sync.',
        );
        onBusy(false);
        refresh();
        return;
      }
    } catch {
      setNotice('Could not check available space. Please try again.');
      onBusy(false);
      return;
    } finally {
      setChecking(false);
    }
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
        if (
          await upload(files[i], extra ? tags : '', extra ? note : '', userID, (percent) =>
            setBatch({ ...state, percent }),
          )
        )
          duplicate++;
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
        <button
          className="btn ghost sm"
          aria-expanded={extra}
          disabled={!!busy}
          onClick={() => expand(!extra)}
        >
          Add tags or note to upload
        </button>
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
      {extra && (
        <div className="cas-row">
          <input
            className="input"
            disabled={!!busy}
            aria-label="Upload tags"
            placeholder="Tags, comma-separated"
            value={tags}
            onChange={(e) => setTags(e.target.value)}
          />
          <input
            className="input"
            disabled={!!busy}
            aria-label="Upload note"
            placeholder="Upload note"
            maxLength={1000}
            value={note}
            onChange={(e) => setNote(e.target.value)}
          />
        </div>
      )}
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
        {notice && <p role="alert">{notice}</p>}
        {checking ? (
          <p>Checking available space…</p>
        ) : (
          busy && (
            <div className="cas-progress">
              {batch.name} · {batch.percent}%
              <progress aria-label="Current file" max={100} value={batch.percent} />
              {batch.done} of {batch.count} saved
              <progress aria-label="Batch" max={batch.count * 100} value={batch.done * 100 + batch.percent} />
            </div>
          )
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

type Page = { items: Item[]; total: number; total_pages: number; page: number };
function splitTags(value: string) {
  return value
    .toLowerCase()
    .split(/[,\s]+/)
    .filter(Boolean);
}
function location(item: Item) {
  if (item.sync_state === 'synced' || item.sync_state === 'cloud_only')
    return item.on_server ? 'Cloud + Local' : 'Cloud Only';
  return 'Waiting to Sync';
}
const deletion = 'Delete these files from Cassetto? Existing cloud backups will remain.';
function TextPreview({ url }: { url: string }) {
  const [text, setText] = useState('');
  useEffect(() => {
    const xhr = new XMLHttpRequest();
    xhr.open('GET', url, true);
    xhr.setRequestHeader('Range', 'bytes=0-65535');
    xhr.onload = () => {
      if (xhr.status === 200 || xhr.status === 206) setText(xhr.responseText);
    };
    xhr.send();
    return () => xhr.abort();
  }, [url]);
  return text ? <pre>{text}</pre> : null;
}
type Library = Summary['tags'];
function TagManager({
  library,
  close,
  refresh,
}: {
  library: Library;
  close: () => void;
  refresh: () => void;
}) {
  const [busy, lock] = useState(false);
  const [error, fail] = useState('');
  async function change(tag: string, remove: boolean) {
    const next = remove
      ? ''
      : window
          .prompt('Rename “' + tag + '” across your library', tag)
          ?.trim()
          .toLowerCase();
    if (remove) {
      if (!window.confirm('Remove “' + tag + '” from all items? Your files will stay in Cassetto.')) return;
    } else if (!next || next === tag) return;
    lock(true);
    fail('');
    try {
      await api(
        'tags/' + encodeURIComponent(tag),
        remove ? 'DELETE' : 'PATCH',
        remove ? undefined : { tag: next },
      );
      refresh();
    } catch (e) {
      fail(errorMessage(e));
    } finally {
      lock(false);
    }
  }
  return (
    <Modal open className="cas-dialog" title="Manage Tags" onClose={close}>
      <div className="cas-inspector">
        <small>
          {library.length
            ? 'Changes apply to every item with this tag. Renaming to an existing tag combines them.'
            : 'Add a tag to a file to see it here.'}
        </small>
        {library.map(({ tag, count }) => (
          <div key={tag} className="cas-row cas-manage">
            <strong>
              {tag} ({count})
            </strong>
            <button className="btn sm" disabled={busy} onClick={() => change(tag, false)}>
              Rename
            </button>
            <button className="btn sm danger" disabled={busy} onClick={() => change(tag, true)}>
              Delete
            </button>
          </div>
        ))}
      </div>
      {error && <p role="alert">{error}</p>}
    </Modal>
  );
}

function Inspector({
  items,
  url,
  library,
  close,
  refresh,
}: {
  items: Item[];
  url?: string;
  library: Library;
  close: () => void;
  refresh: (saved?: Item) => void;
}) {
  const item = url ? items[0] : undefined;
  const attached = Array.from(new Set(items.reduce<string[]>((all, i) => all.concat(i.tags), [])));
  const common = attached.filter((t) => items.every((i) => i.tags.includes(t)));
  const [tags, setTags] = useState(common);
  const [mixed, setMixed] = useState(attached.filter((t) => !common.includes(t)));
  const [draft, type] = useState('');
  const [note, setNote] = useState(item?.note || '');
  const [busy, lock] = useState(false);
  const [error, fail] = useState('');
  const choices = Array.from(new Set(library.map((t) => t.tag).concat(attached, tags)));
  const search = draft.trim().toLowerCase();
  function toggle(t: string) {
    setTags(tags.includes(t) ? tags.filter((v) => v !== t) : tags.concat(t));
    setMixed(mixed.filter((v) => v !== t));
    type('');
  }
  function add() {
    if (!search) return;
    if (!/^[a-z0-9_-]{1,32}$/.test(search)) {
      fail('Use 1–32 letters (a–z), digits, hyphens or underscores.');
      return;
    }
    fail('');
    if (!tags.includes(search)) toggle(search);
    else type('');
  }
  async function submit(remove = false) {
    if (remove && !window.confirm(deletion)) return;
    lock(true);
    try {
      let saved: Item | undefined;
      if (item) {
        saved = await api<Item>(
          'items/' + item.id,
          remove ? 'DELETE' : 'PATCH',
          remove ? undefined : { tags, note },
        );
      } else {
        const add = tags.filter((t) => !common.includes(t));
        const remove = attached.filter((t) => !tags.includes(t) && !mixed.includes(t));
        if (add.length || remove.length)
          await api('items/batch-tags', 'POST', { item_ids: items.map((i) => i.id), add, remove });
      }
      refresh(saved);
      close();
    } catch (e) {
      fail(errorMessage(e));
      lock(false);
    }
  }
  return (
    <Modal
      open
      wide
      className="cas-dialog"
      title={item ? item.original_filename : 'Edit tags · ' + items.length + ' selected'}
      onClose={() => {
        if (!busy) close();
      }}
    >
      <div className="cas-inspector">
        {item && url && (
          <>
            {item.media_kind === 'photo' ? (
              <img src={url} alt={item.original_filename} />
            ) : item.media_kind === 'video' ? (
              <video src={url} playsInline controls />
            ) : item.mime_type.startsWith('text/') ? (
              <TextPreview url={url} />
            ) : null}
            <div className="cas-row">
              <strong>{location(item)}</strong>
              <span>{fileSize(item.size_bytes)}</span>
              <a className="btn sm" href={url} download={item.original_filename}>
                Download
              </a>
            </div>
            <label>
              Notes
              <textarea
                className="input"
                rows={3}
                maxLength={1000}
                value={note}
                onChange={(e) => setNote(e.target.value)}
              />
            </label>
          </>
        )}
        <strong>Tags</strong>
        {mixed.length > 0 && (
          <small> · − means some files have this tag. Tap to add to all, twice to remove from all.</small>
        )}
        <div className="cas-row">
          <input
            className="input"
            aria-label="New tag"
            placeholder="New tag"
            value={draft}
            onChange={(e) => type(e.target.value)}
            onKeyDown={(e) => {
              if (e.key === 'Enter' || e.key === ',') {
                e.preventDefault();
                add();
              }
            }}
          />
          <button className="btn sm" disabled={!search} onClick={add}>
            Add
          </button>
        </div>
        <div className="cas-row cas-filters">
          {choices
            .filter((t) => t.includes(search))
            .map((t) => (
              <button
                key={t}
                className={'btn sm ' + (tags.includes(t) ? 'primary' : '')}
                aria-pressed={mixed.includes(t) ? 'mixed' : tags.includes(t)}
                onClick={() => toggle(t)}
              >
                {tags.includes(t) ? '✓ ' : mixed.includes(t) ? '− ' : ''}
                {t}
              </button>
            ))}
        </div>
        <small>Up to 20 tags per item · 1–32 letters (a–z), digits, hyphens or underscores</small>
      </div>
      {error && <p role="alert">{error}</p>}
      <div className="modal-actions">
        {item && (
          <button className="btn danger" disabled={busy} onClick={() => submit(true)}>
            Delete
          </button>
        )}
        <button className="btn" disabled={busy} onClick={close}>
          Cancel
        </button>
        <button className="btn primary" disabled={busy} onClick={() => submit()}>
          Save
        </button>
      </div>
    </Modal>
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
  const [page, setPage] = useState(1);
  const [total, count] = useState(0);
  const [pages, setPages] = useState(1);
  const [storage, setStorage] = useState('all');
  const [tag, setTag] = useState('');
  const [batchTags, setBatchTags] = useState<Item[]>();
  const [managing, manage] = useState(false);
  const [selected, select] = useState<string[]>([]);
  const [version, reload] = useState(0);
  const [preview, show] = useState<{ item: Item; url: string }>();
  const [zip, setZip] = useState('');
  const [busy, setBusy] = useState(false);
  const [receipt, clearReceipt] = useState(0);
  const [uploading, setUploading] = useState(false);
  const [error, setError] = useState('');

  const refresh = () => reload((n) => n + 1);
  const reset = () => {
    select([]);
    setZip('');
    setPage(1);
    setBatchTags(undefined);
  };
  const report = (e: unknown) => app.toast(errorMessage(e), 'error');
  useEffect(() => {
    let live = true;
    Promise.all([api<Summary>('summary'), api<Album[]>('albums?limit=100')]).then(
      ([stats, groups]) => {
        if (live) {
          setSummary(stats);
          setAlbums(groups);
          setTag((current) => (stats.tags.some((t) => t.tag === current) ? current : ''));
        }
      },
      (e) => {
        if (live) report(e);
      },
    );
    return () => {
      live = false;
    };
  }, [version]);
  useEffect(() => {
    let live = true;
    const timer = window.setTimeout(() => {
      api<Page>(
        'items?page=' +
          page +
          '&storage=' +
          storage +
          '&kind=' +
          (kinds[tabs.indexOf(tab)] || 'all') +
          '&album_id=' +
          album +
          '&tag=' +
          encodeURIComponent(tag) +
          '&q=' +
          encodeURIComponent(query),
      ).then(
        (list) => {
          if (!live) return;
          const last = Math.max(list.total_pages, 1);
          if (page > last) {
            setPage(last);
            return;
          }
          setError('');
          setItems(list.items);
          select((ids) => ids.filter((id) => list.items.some((item) => item.id === id)));
          count(list.total);
          setPages(last);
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
  }, [tab, query, version, page, album, storage, tag]);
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
      select([]);
      setZip('');
      setBatchTags(undefined);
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
      api<Page>('items?id=' + match[1]).then(({ items: list }) => {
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
          <div>
            <strong>Cloud Vault</strong>
            {summary.cloud_items} items · {fileSize(summary.cloud_bytes)}
            <small>
              {summary.cloud_connected && summary.sync_enabled ? (
                'Backed up & encrypted'
              ) : (
                <span className="pill">
                  {summary.cloud_connected ? 'Cloud sync paused' : 'Cloud sync disconnected'}
                </span>
              )}
            </small>
          </div>
          <div>
            <strong>Local Cache</strong>
            {summary.local_items} items · {fileSize(summary.local_bytes)}
            <small>{fileSize(summary.staging_available_bytes)} available before next sync</small>
          </div>
          <div>
            <strong>Waiting to Sync</strong>
            {summary.queued_items
              ? summary.queued_items + ' items · ' + fileSize(summary.queued_bytes)
              : 'All items synced'}
          </div>
        </div>
      )}
      {summary && summary.staging_used_bytes > summary.hot_cache_cap_bytes * 0.7 && (
        <p className="cas-saved" role="status">
          {fileSize(summary.staging_available_bytes)} available before next sync. The next sync will back up
          uploaded files to Cloud Vault and free space for more.
        </p>
      )}
      {!(tab === 'Albums' && !album) && (
        <div className="cas-row cas-filters" role="group" aria-label="Storage">
          {['All', 'Cloud Vault', 'Local Cache', 'Waiting to Sync'].map((label, i) => {
            const key = ['all', 'cloud', 'server', 'queued'][i];
            return (
              <button
                key={key}
                className={'btn sm ' + (storage === key ? 'primary' : '')}
                aria-pressed={storage === key}
                onClick={() => {
                  reset();
                  setStorage(key);
                }}
              >
                {label}
              </button>
            );
          })}
          <select
            className="input"
            aria-label="Filter by tag"
            value={tag}
            onChange={(e) => {
              reset();
              setTag(e.target.value);
            }}
          >
            <option value="">All tags</option>
            {summary?.tags.map((t) => (
              <option key={t.tag} value={t.tag}>
                {t.tag} ({t.count})
              </option>
            ))}
          </select>
          <input
            className="input"
            type="search"
            aria-label="Search files"
            placeholder="Search filenames, notes and tags"
            value={query}
            onChange={(e) => {
              reset();
              setQuery(e.target.value);
            }}
          />
        </div>
      )}
      {(tab !== 'Albums' || album) && (
        <div className="cas-row cas-filters cas-quick" role="group" aria-label="Quick tag filters">
          {summary?.tags.map(({ tag: t }) => (
            <button
              className={'btn sm ' + (tag === t ? 'primary' : '')}
              key={t}
              aria-pressed={tag === t}
              onClick={() => {
                reset();
                setTag(tag === t ? '' : t);
              }}
            >
              {t}
            </button>
          ))}
        </div>
      )}
      <div className="cas-row cas-filters" role="group" aria-label="Media">
        <button className="btn sm" onClick={() => manage(true)}>
          Manage Tags
        </button>
        {tabs.map((t) => (
          <button
            key={t}
            className={'btn sm ' + (t === tab ? 'primary' : 'ghost')}
            aria-pressed={t === tab}
            onClick={() => {
              reset();
              setTab(t);

              setAlbum('');
            }}
          >
            {t}
          </button>
        ))}
        {(tab !== 'Albums' || album) && (
          <small>
            Page {page} of {pages} · {total} items
          </small>
        )}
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
          <div className="cas-albums">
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
          </div>
        </section>
      ) : (
        <>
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
          {!!selected.length && (
            <fieldset disabled={busy || uploading} className="cas-row cas-tools">
              <legend>{selected.length} selected</legend>
              <button
                className="btn sm"
                onClick={() => setBatchTags(items.filter((i) => selected.includes(i.id)))}
              >
                Edit tags
              </button>
              <select
                className="input"
                aria-label="Move to Album"
                value=""
                onChange={(e) => {
                  const group = albums.find((a) => a.id === e.target.value);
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
                  </option>
                ))}
              </select>
              <button
                className="btn danger"
                onClick={() => {
                  if (window.confirm(deletion)) void mutate('items', 'DELETE');
                }}
              >
                Delete
              </button>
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
                  <div className="cas-name">
                    <input
                      aria-label={'Select ' + item.original_filename}
                      type="checkbox"
                      checked={checked}
                      onChange={() => {
                        setZip('');
                        select(checked ? selected.filter((id) => id !== item.id) : selected.concat(item.id));
                      }}
                    />
                    <button title={item.original_filename} onClick={() => open(item)}>
                      {item.original_filename}
                    </button>
                  </div>
                  <small className="pill">{location(item)}</small>
                  <div className="cas-chips">
                    {item.note && <span>Note</span>}
                    {item.tags.slice(0, 2).map((t) => (
                      <span key={t}>{t}</span>
                    ))}
                    {item.tags.length > 2 && <span>+{item.tags.length - 2}</span>}
                  </div>
                </article>
              );
            })}
          </div>
          {!items.length && !error && (
            <p className="muted">{summary ? 'No files here yet.' : 'Loading files…'}</p>
          )}
          <div className="pager small">
            <button
              className="btn sm"
              disabled={page <= 1}
              onClick={() => {
                reset();
                setPage(page - 1);
                window.scrollTo(0, 0);
              }}
            >
              Previous
            </button>
            <span>
              Page {page} of {pages} ({total} items)
            </span>
            <button
              className="btn sm"
              disabled={page >= pages}
              onClick={() => {
                reset();
                setPage(page + 1);
                window.scrollTo(0, 0);
              }}
            >
              Next
            </button>
          </div>
        </>
      )}
      {managing && <TagManager library={summary?.tags || []} close={() => manage(false)} refresh={refresh} />}
      {(preview || batchTags) && (
        <Inspector
          items={preview ? [preview.item] : batchTags || []}
          url={preview?.url}
          library={summary?.tags || []}
          close={() => {
            show(undefined);
            setBatchTags(undefined);
          }}
          refresh={(saved) => {
            if (saved) setItems((old) => old.map((i) => (i.id === saved.id ? saved : i)));
            select([]);
            setZip('');
            refresh();
          }}
        />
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
          <p>Sign in to access your files.</p>
          <button className="btn primary" onClick={app.openSignIn}>
            Sign in
          </button>
        </section>
      )}
    </View>
  );
}
