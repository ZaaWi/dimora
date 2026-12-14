// build-worker.mjs pins this cache to the exact public files in the build.
const prefix = 'dimora-shell-';
const version = prefix + '__VERSION__';
const files = [/* files */];

self.addEventListener('install', (event) => {
  event.waitUntil(caches.open(version).then((cache) => cache.addAll(['/', ...files])));
});

self.addEventListener('activate', (event) => {
  event.waitUntil(
    (async () => {
      const keys = await caches.keys();
      await Promise.all(
        keys.filter((key) => key.startsWith(prefix) && key !== version).map((key) => caches.delete(key)),
      );
      await self.clients.claim();
    })(),
  );
});

self.addEventListener('fetch', (event) => {
  const request = event.request;
  if (request.method !== 'GET' || request.headers.has('Range')) return;
  const url = new URL(request.url);
  if (url.origin !== self.location.origin || url.search || url.pathname.startsWith('/api/')) return;

  // Dimora uses hash routes. No other navigation, ticket or download belongs here.
  const html = request.mode === 'navigate' && (url.pathname === '/' || url.pathname === '/index.html');
  if (!html && !files.includes(url.pathname)) return;
  event.respondWith(
    (async () => {
      const cache = await caches.open(version);
      // Keep the install-time / paired with its bundles while a newer worker waits.
      const path = html ? '/index.html' : url.pathname;
      if (!html) {
        const cached = await cache.match(path);
        if (cached) return cached;
      }
      try {
        await cache.add(new Request(path, { cache: 'no-cache', redirect: 'error' }));
      } catch (error) {
        const fallback = await cache.match(html ? '/' : path);
        if (fallback) return fallback;
        throw error;
      }
      return cache.match(path);
    })(),
  );
});
