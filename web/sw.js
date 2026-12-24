// Minimal service worker: cache the app shell so Pocket KVM is installable and
// opens instantly. Live video/input never touch the cache (different origins of
// freshness): only static assets are cached, everything else goes to network.
const CACHE = "pocket-kvm-v1";
const SHELL = ["./", "index.html", "app.js", "style.css", "manifest.webmanifest", "icons/icon.svg"];

self.addEventListener("install", (e) => {
  e.waitUntil(caches.open(CACHE).then((c) => c.addAll(SHELL)).then(() => self.skipWaiting()));
});
self.addEventListener("activate", (e) => {
  e.waitUntil(caches.keys().then((ks) => Promise.all(ks.filter((k) => k !== CACHE).map((k) => caches.delete(k)))).then(() => self.clients.claim()));
});
self.addEventListener("fetch", (e) => {
  const url = new URL(e.request.url);
  // Only cache-first for shell assets; never for API, WS, snapshots.
  if (e.request.method !== "GET" || url.pathname.startsWith("/api/") || url.pathname.startsWith("/ws/") || url.pathname.startsWith("/snapshot")) {
    return; // default network handling
  }
  e.respondWith(caches.match(e.request).then((hit) => hit || fetch(e.request)));
});
