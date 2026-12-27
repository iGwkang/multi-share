/* multi-share Service Worker 流式下载降级（面向不支持 showSaveFilePicker 的浏览器） */
const streams = new Map();

self.addEventListener('install', () => {
  self.skipWaiting();
});

self.addEventListener('activate', (event) => {
  event.waitUntil(self.clients.claim());
});

self.addEventListener('message', (event) => {
  const data = event.data;
  if (!data || data.type !== 'register-stream') return;
  const port = event.ports && event.ports[0];
  if (!port) return;
  streams.set(data.id, {
    filename: data.filename || 'download',
    size: data.size || 0,
    port,
  });
  port.postMessage({ type: 'ready' });
});

function encodeFilename(name) {
  return encodeURIComponent(String(name || 'download')).replace(/['()]/g, escape);
}

self.addEventListener('fetch', (event) => {
  const url = new URL(event.request.url);
  if (!url.pathname.startsWith('/_mshare_stream/')) return;
  const id = url.pathname.slice('/_mshare_stream/'.length);
  const entry = streams.get(id);
  if (!entry) {
    event.respondWith(new Response('流式下载会话不存在或已过期', { status: 404 }));
    return;
  }
  streams.delete(id);

  const stream = new ReadableStream({
    start(controller) {
      entry.port.onmessage = (ev) => {
        const msg = ev.data;
        if (!msg) return;
        if (msg.type === 'chunk') {
          controller.enqueue(msg.chunk);
        } else if (msg.type === 'end') {
          controller.close();
          entry.port.close();
        } else if (msg.type === 'error') {
          controller.error(new Error(msg.message || '流式下载失败'));
          entry.port.close();
        }
      };
    },
    cancel() {
      entry.port.postMessage({ type: 'cancel' });
      entry.port.close();
    },
  });

  const headers = new Headers({
    'Content-Type': 'application/octet-stream',
    'Content-Disposition': `attachment; filename*=UTF-8''${encodeFilename(entry.filename)}`,
    'Cache-Control': 'no-store',
  });
  if (entry.size > 0) {
    headers.set('Content-Length', String(entry.size));
  }
  event.respondWith(new Response(stream, { headers }));
});
