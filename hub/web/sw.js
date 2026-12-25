// RaidPilot's service worker. It caches nothing: it only shows one-time code notifications
// (phones need a service worker for that) and, when one is clicked, brings the hub forward
// with the code ready to copy.
self.addEventListener('install', () => self.skipWaiting());
self.addEventListener('activate', (e) => e.waitUntil(self.clients.claim()));
self.addEventListener('notificationclick', (e) => {
  e.notification.close();
  const data = e.notification.data || {};
  e.waitUntil((async () => {
    const wins = await self.clients.matchAll({ type: 'window', includeUncontrolled: true });
    const win = wins.find((w) => new URL(w.url).origin === self.location.origin);
    if (win) {
      await win.focus();
      win.postMessage({ type: 's71-code', id: data.id });
      return;
    }
    await self.clients.openWindow('/#/clipboard');
  })());
});
