// sw.js: the service worker. Browsers require one before a site can be installed
// as an app (and PWABuilder checks for it before packaging for the Microsoft Store).
// It only caches the static client files, so the app window can still open when
// the network drops. It never touches the game socket, login, or any POST.

const CACHE = "faceoff-v1"; // bump the number to throw away the old cache
const STATIC = [
  "/",
  "/game.js",
  "/three.min.js",
  "/manifest.json",
  "/icons/icon-192.png",
  "/icons/icon-512.png",
];

// Install: download the static files into the cache.
self.addEventListener("install", event => {
  event.waitUntil(caches.open(CACHE).then(cache => cache.addAll(STATIC)));
  self.skipWaiting(); // start using this version without waiting for old tabs to close
});

// Activate: delete caches from older versions.
self.addEventListener("activate", event => {
  event.waitUntil(
    caches.keys()
      .then(keys => Promise.all(keys.filter(k => k !== CACHE).map(k => caches.delete(k))))
      .then(() => self.clients.claim())
  );
});

// Fetch: network first, cache only as a fallback, and only for the static files.
self.addEventListener("fetch", event => {
  const url = new URL(event.request.url);
  const isStatic = event.request.method === "GET"
    && url.origin === self.location.origin
    && STATIC.includes(url.pathname);
  if (!isStatic) return; // /ws, /login, /register, /logout, /me, POSTs: browser handles them normally

  event.respondWith(
    fetch(event.request)
      .then(res => {
        if (res.ok) {
          const copy = res.clone(); // a response body can be read once, so cache a copy
          caches.open(CACHE).then(cache => cache.put(event.request, copy));
        }
        return res;
      })
      .catch(() => caches.match(event.request, { ignoreSearch: true })
        .then(hit => hit || Response.error()))
  );
});
