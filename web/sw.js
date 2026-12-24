// Replace older cache-first shells. A disconnected KVM cannot operate offline.
self.addEventListener("install", (e) => e.waitUntil(self.skipWaiting()));
self.addEventListener("activate", (e) =>
  e.waitUntil(
    (async () => {
      let migrated = false;
      for (const key of await caches.keys()) {
        if (key.startsWith("pocket-kvm-")) {
          await caches.delete(key);
          migrated = true;
        }
      }
      await self.clients.claim();
      // Only a legacy cache can strand a previously installed player on the old protocol.
      if (migrated) {
        const windows = await self.clients.matchAll({ type: "window" });
        for (const client of windows) {
          const url = new URL(client.url);
          if (url.pathname === "/" || url.pathname === "/index.html")
            await client.navigate(url.origin + "/");
        }
      }
    })(),
  ),
);
