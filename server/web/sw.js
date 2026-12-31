// 알림을 띄우고 누르면 원격 브라우저 탭으로 돌아오게 하는 일만 한다. 화면 파일은 저장하지 않는다.
self.addEventListener('install', () => self.skipWaiting());
self.addEventListener('activate', (e) => e.waitUntil(self.clients.claim()));
self.addEventListener('notificationclick', (e) => {
  e.notification.close();
  e.waitUntil(self.clients.matchAll({ type: 'window', includeUncontrolled: true }).then((all) => {
    if (!all.length) return self.clients.openWindow('./');
    all[0].postMessage({ open: e.notification.data });
    return all[0].focus();
  }));
});
