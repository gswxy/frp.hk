/* FRP.HK smart direct — Service Worker.
 *
 * Registered at scope "/" ONLY when the site itself ships no Service
 * Worker. Navigations, APIs and anything sensitive stay on the network;
 * accelerable same-origin GETs (images, video, audio, fonts, archives)
 * are served through the page's direct DataChannel with transparent
 * network fallback.
 */
'use strict';

var ACCEL_EXT = /\.(png|jpe?g|gif|webp|avif|bmp|svgz|ico|mp4|webm|mkv|mov|m4v|mp3|ogg|flac|wav|opus|woff2?|ttf|otf|eot|zip|tar|gz|bz2|xz|7z|rar|iso|pdf|apk|dmg|exe|msi|bin|iso)(\?|$)/i;
var ACCEL_MIME = /^(image\/|video\/|audio\/|font\/|application\/octet-stream|application\/pdf|application\/zip|application\/x-)/i;
var PATH_DENY = /(\?|&)(token|secret|password|apikey|api_key|auth)=|\/(\.well-known|wp-admin|wp-login|admin|login|logout|signin|signup|api|graphql)(\/|$)/i;

self.addEventListener('install', function (event) {
  self.skipWaiting();
});

self.addEventListener('activate', function (event) {
  event.waitUntil(self.clients.claim());
});

self.addEventListener('fetch', function (event) {
  var req = event.request;

  // Only accelerate same-origin, cacheable, idempotent subresource GETs.
  if (req.method !== 'GET') return;
  if (req.mode === 'navigate') return;
  var url;
  try { url = new URL(req.url); } catch (e) { return; }
  if (url.origin !== self.location.origin) return;
  if (PATH_DENY.test(url.pathname + url.search)) return;
  if (req.cache === 'only-if-cached') return;
  if (req.credentials && req.credentials !== 'omit' && req.credentials !== 'same-origin') return;

  var accel =
    ACCEL_EXT.test(url.pathname) ||
    (req.destination && ['image', 'video', 'audio', 'font'].indexOf(req.destination) >= 0);
  if (!accel) {
    // Content-type sniffing is not possible pre-fetch; destinations and
    // extensions cover the practical cases.
    return;
  }

  event.respondWith(serveDirect(event, req, url));
});

function serveDirect(event, req, url) {
  return findClient().then(function (client) {
    if (!client) return fetch(req);

    var range = req.headers.get('range') || '';
    var chan = new MessageChannel();
    var payload = {
      type: 'frphk:fetch',
      id: 'sw' + Date.now().toString(36) + Math.random().toString(36).slice(2, 8),
      path: url.pathname + url.search,
      range: range
    };

    return new Promise(function (resolve) {
      var settled = false;
      var timer = setTimeout(function () {
        if (!settled) { settled = true; resolve(fetch(req)); }
      }, 8000);

      chan.port1.onmessage = function (ev) {
        if (settled) return;
        settled = true;
        clearTimeout(timer);
        var msg = ev.data;
        if (!msg || !msg.ok) {
          resolve(fetch(req));
          return;
        }
        try {
          var headers = new Headers(msg.headers || {});
          headers.set('X-FRPHK-Direct', '1');
          headers.delete('content-encoding'); // body was already decoded
          headers.delete('content-length');
          if (msg.length) headers.set('content-length', String(msg.length));
          if (msg.sha256) headers.set('X-FRPHK-SHA256', msg.sha256);
          var init = { status: msg.status || 200, headers: headers };
          if ((msg.status || 200) === 206) {
            // Range responses keep the original Content-Range header.
          }
          resolve(new Response(msg.body, init));
        } catch (e) {
          resolve(fetch(req));
        }
      };
      client.postMessage(payload, [chan.port2]);
    }).catch(function () {
      return fetch(req);
    });
  });
}

function findClient() {
  return self.clients.matchAll({ type: 'window', includeUncontrolled: true }).then(function (clients) {
    for (var i = 0; i < clients.length; i++) {
      var c = clients[i];
      if (c.url && c.url.indexOf(self.location.origin) === 0) return c;
    }
    return null;
  });
}
