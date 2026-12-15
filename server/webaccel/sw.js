// Use only the requesting page's DataChannel. The network remains the
// authoritative fallback if that page has closed or rejects a transfer.
'use strict';
const asset = /\.(png|jpe?g|gif|webp|avif|bmp|ico|mp4|webm|mkv|mov|m4v|mp3|ogg|flac|wav|opus|woff2?|ttf|otf|eot|zip|tar|gz|bz2|xz|7z|rar|iso|pdf|apk|dmg|exe|msi|bin)$/i;
const sensitive = /\/(\.|admin\/|wp-admin\/|wp-login\.|login\/|logout\/|signin\/|signup\/|auth\/|api\/|graphql\/|pay\/|payment\/|checkout\/|account\/|private\/|ws\/)/i;
self.addEventListener('install', e => e.waitUntil(self.skipWaiting()));
self.addEventListener('activate', e => e.waitUntil(self.clients.claim()));
self.addEventListener('fetch', e => {
  const r = e.request;
  if (!e.clientId || r.method !== 'GET' || r.mode === 'navigate' || r.cache === 'only-if-cached' ||
      r.credentials === 'include' || r.headers.has('authorization') || r.headers.has('upgrade')) return;
  const u = new URL(r.url);
  if (u.origin !== self.location.origin || u.search || !asset.test(u.pathname) || sensitive.test(u.pathname)) return;
  e.respondWith(getAsset(e.clientId,r,u.pathname).catch(() => fetch(r)));
});
async function getAsset(clientId, request, path) {
  const client = await self.clients.get(clientId);
  if (!client || request.signal.aborted) throw Error('Page gone');
  const {port1,port2} = new MessageChannel();
  const range = request.headers.get('range') || '';
  const msg = await new Promise((resolve,reject) => {
    const timer = setTimeout(cancel,60000);
    function cleanup() {
      clearTimeout(timer);
      request.signal.removeEventListener('abort',cancel);
      port1.close();
    }
    function cancel() {
      port1.postMessage({cancel:true});
      cleanup();
      reject(Error('Request cancelled'));
    }
    request.signal.addEventListener('abort',cancel,{once:true});
    port1.onmessage = event => {cleanup();resolve(event.data);};
    try { client.postMessage({type:'frphk:fetch',path,range},[port2]); }
    catch (error) { cleanup(); reject(error); }
  });
  if (!msg.ok || !msg.sha256 || ![200,206].includes(msg.status)) throw Error('Use network');
  const headers = new Headers(msg.headers);
  headers.set('X-FRPHK-Direct','1');
  headers.set('X-FRPHK-SHA256',msg.sha256);
  headers.set('Content-Length',String(msg.body.byteLength));
  return new Response(msg.body, {headers,status:msg.status});
}
