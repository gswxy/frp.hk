/* FRP.HK smart direct — browser loader.
 *
 * Served same-origin by the FRP.HK reverse proxy on sites whose owner
 * enabled "smart direct". The visitor's first paint is untouched: this
 * script runs after DOMContentLoaded, negotiates a WebRTC DataChannel
 * with the site's origin device, and only then registers a Service
 * Worker that serves accelerable subresources over the direct channel.
 * Everything falls back to normal HTTP on any failure.
 */
(function () {
  'use strict';

  // Feature and environment gates: never interfere with frames, bots or
  // insecure contexts (Service Workers and WebRTC need HTTPS).
  var BOT_RE = /(Googlebot|Bingbot|Baiduspider|YandexBot|DuckDuckBot|Slurp|facebookexternalhit|Twitterbot|AhrefsBot|SemrushBot|MJ12bot|DotBot|PetalBot|Bytespider|Sogou|ia_archiver)/i;
  if (window.top !== window.self) return;
  if (!window.isSecureContext) return;
  if (!window.RTCPeerConnection || !navigator.serviceWorker) return;
  if (BOT_RE.test(navigator.userAgent)) return;

  var API = '/.frphk/api/';
  var MAX_FRAME = 16 * 1024 * 1024;

  // ---- DataChannel HTTP protocol (mirrors the device implementation) ----
  var F_REQ = 1, F_CANCEL = 2, F_RESP = 3, F_CHUNK = 4, F_END = 5, F_ERR = 6;

  function Direct(api) {
    this.api = api;      // {sid, token}
    this.pc = null;
    this.dc = null;
    this.ready = false;
    this.seq = 0;
    this.pending = new Map(); // id → {header, chunks controller, resolve…}
    this.rxBuffer = null;     // partial frame assembly
  }

  Direct.prototype.connect = function (stun) {
    var self = this;
    return new Promise(function (resolve, reject) {
      var cfg = {};
      if (stun) cfg.iceServers = [{ urls: stun }];
      var pc;
      try { pc = new RTCPeerConnection(cfg); } catch (e) { reject(e); return; }
      self.pc = pc;
      var dc = pc.createDataChannel('frphk', { ordered: true });
      self.dc = dc;
      var settled = false;
      dc.binaryType = 'arraybuffer';
      dc.onopen = function () {
        settled = true;
        self.ready = true;
        resolve(self);
      };
      dc.onclose = function () { self.ready = false; self.failAll('channel closed'); };
      dc.onerror = function () { if (!settled) { settled = true; reject(new Error('channel error')); } };
      dc.onmessage = function (ev) { self.onMessage(ev.data); };

      pc.createOffer().then(function (offer) {
        return pc.setLocalDescription(offer);
      }).then(function () {
        return waitIce(pc, 4000);
      }).then(function () {
        return fetch(API + 'offer', {
          method: 'POST',
          headers: { 'content-type': 'application/json' },
          body: JSON.stringify({ sid: self.api.sid, sdp: JSON.stringify({ type: 'offer', sdp: pc.localDescription.sdp }) })
        });
      }).then(function (r) {
        if (!r.ok) throw new Error('offer rejected');
        return pollAnswer(self.api.sid, 25000);
      }).then(function (answerSdp) {
        return pc.setRemoteDescription({ type: 'answer', sdp: answerSdp });
      }).catch(function (err) {
        if (!settled) { settled = true; reject(err); }
      });
    });
  };

  function waitIce(pc, capMs) {
    return new Promise(function (resolve) {
      if (pc.iceGatheringState === 'complete') return resolve();
      var done = false;
      var timer = setTimeout(function () { if (!done) { done = true; resolve(); } }, capMs);
      pc.addEventListener('icegatheringstatechange', function () {
        if (pc.iceGatheringState === 'complete' && !done) {
          done = true; clearTimeout(timer); resolve();
        }
      });
    });
  }

  function pollAnswer(sid, timeoutMs) {
    var deadline = Date.now() + timeoutMs;
    function attempt() {
      return fetch(API + 'answer?sid=' + encodeURIComponent(sid)).then(function (r) {
        if (!r.ok) throw new Error('answer poll failed');
        return r.json();
      }).then(function (j) {
        if (j.sdp) return j.sdp;
        if (j.error) throw new Error(j.error);
        if (Date.now() > deadline) throw new Error('answer timeout');
        return new Promise(function (res) { setTimeout(res, 800); }).then(attempt);
      });
    }
    return attempt();
  }

  Direct.prototype.onMessage = function (buf) {
    var bytes = new Uint8Array(buf);
    if (this.rxBuffer) {
      var merged = new Uint8Array(this.rxBuffer.length + bytes.length);
      merged.set(this.rxBuffer); merged.set(bytes, this.rxBuffer.length);
      this.rxBuffer = null; bytes = merged;
    }
    while (bytes.length >= 5) {
      var len = (bytes[1] << 24) | (bytes[2] << 16) | (bytes[3] << 8) | bytes[4];
      len = len >>> 0;
      if (len > MAX_FRAME) { this.failAll('oversized frame'); return; }
      if (bytes.length < 5 + len) { this.rxBuffer = bytes; return; }
      var payload = bytes.subarray(5, 5 + len);
      this.handleFrame(bytes[0], payload);
      bytes = bytes.subarray(5 + len);
    }
    if (bytes.length > 0) this.rxBuffer = bytes;
  };

  Direct.prototype.handleFrame = function (type, payload) {
    var text = new TextDecoder().decode(payload);
    var msg;
    try { msg = JSON.parse(text); } catch (e) { msg = {}; }
    var entry = msg.id ? this.pending.get(msg.id) : null;
    switch (type) {
      case F_RESP:
        if (!entry) break;
        entry.header = msg;
        if (entry.onHeader) entry.onHeader(msg);
        break;
      case F_CHUNK:
        if (!entry) break;
        entry.chunks.push(payload);
        if (entry.onChunk) entry.onChunk(payload);
        break;
      case F_END:
        if (!entry) break;
        entry.trailer = msg;
        entry.done = true;
        if (entry.onEnd) entry.onEnd(msg);
        this.pending.delete(msg.id);
        break;
      case F_ERR:
        if (entry) {
          entry.error = msg.error || 'direct error';
          if (entry.onError) entry.onError(entry.error);
          this.pending.delete(msg.id);
        }
        break;
    }
  };

  Direct.prototype.sendFrame = function (type, payloadBytes) {
    if (!this.ready) return false;
    var head = new Uint8Array(5);
    head[0] = type;
    head[1] = (payloadBytes.length >>> 24) & 0xff;
    head[2] = (payloadBytes.length >>> 16) & 0xff;
    head[3] = (payloadBytes.length >>> 8) & 0xff;
    head[4] = payloadBytes.length & 0xff;
    try {
      this.dc.send(head);
      // Chunk large payloads to keep SCTP messages well under limits.
      var off = 0;
      while (off < payloadBytes.length) {
        var n = Math.min(65536, payloadBytes.length - off);
        this.dc.send(payloadBytes.subarray(off, off + n));
        off += n;
      }
      return true;
    } catch (e) { return false; }
  };

  // fetchOverDirect performs one GET; resolves with a Response-like view.
  Direct.prototype.fetch = function (path, range) {
    var self = this;
    var id = 'r' + (++this.seq) + '.' + Date.now().toString(36);
    return new Promise(function (resolve, reject) {
      if (!self.ready) { reject(new Error('not ready')); return; }
      var entry = {
        chunks: [], done: false, error: null, header: null,
        onEnd: null, onError: null
      };
      self.pending.set(id, entry);
      var timer = setTimeout(function () {
        if (self.pending.has(id)) {
          self.pending.delete(id);
          reject(new Error('direct fetch timeout'));
        }
      }, 30000);
      entry.onEnd = function () {
        clearTimeout(timer);
        resolve({
          header: entry.header,
          body: concatChunks(entry.chunks),
          trailer: entry.trailer
        });
      };
      entry.onError = function (err) {
        clearTimeout(timer);
        reject(new Error(err));
      };
      var req = JSON.stringify({
        id: id, token: self.api.token, method: 'GET', path: path, range: range || ''
      });
      if (!self.sendFrame(F_REQ, new TextEncoder().encode(req))) {
        clearTimeout(timer);
        self.pending.delete(id);
        reject(new Error('send failed'));
      }
    });
  };

  Direct.prototype.failAll = function (why) {
    this.pending.forEach(function (entry) {
      if (entry.onError) entry.onError(why);
    });
    this.pending.clear();
    this.ready = false;
  };

  function concatChunks(chunks) {
    var total = 0, i;
    for (i = 0; i < chunks.length; i++) total += chunks[i].length;
    var out = new Uint8Array(total);
    var off = 0;
    for (i = 0; i < chunks.length; i++) { out.set(chunks[i], off); off += chunks[i].length; }
    return out;
  }

  // ---- bootstrap ---------------------------------------------------------
  function verifySha256(bytes, wantHex) {
    if (!wantHex || !window.crypto || !crypto.subtle) return Promise.resolve(true);
    return crypto.subtle.digest('SHA-256', bytes).then(function (dig) {
      var hex = Array.prototype.map.call(new Uint8Array(dig), function (b) {
        return b.toString(16).padStart(2, '0');
      }).join('');
      return hex === wantHex;
    }).catch(function () { return true; });
  }

  window.__frphkStart = function () {
    if (window.__frphkState && window.__frphkState.running) return;
    window.__frphkState = { running: true, mode: 'http' };

    fetch(API + 'session', { method: 'POST' }).then(function (r) {
      if (!r.ok) throw new Error('no session');
      return r.json();
    }).then(function (api) {
      if (!api || !api.sid || !api.token) throw new Error('bad session');
      var direct = new Direct(api);
      return direct.connect(api.stun).then(function () {
        window.__frphkState.direct = direct;
        window.__frphkState.mode = 'direct';
        // Sanity probe: fetch "/" headers only (HEAD-like via small GET of
        // the page path is wasteful; verify with the first real asset).
        return registerWorker();
      });
    }).then(function (ok) {
      window.__frphkState.worker = ok;
      if (ok) window.__frphkState.mode = 'direct+worker';
    }).catch(function (err) {
      window.__frphkState.error = String(err && err.message || err);
      window.__frphkState.running = false;
    });
  };

  function registerWorker() {
    return navigator.serviceWorker.getRegistration('/').then(function (existing) {
      // Never hijack a site that ships its own Service Worker at '/'.
      if (existing) return false;
      return navigator.serviceWorker.register('/.frphk/sw.js', { scope: '/' }).then(function (reg) {
        return navigator.serviceWorker.ready.then(function () { return true; });
      });
    }).catch(function () { return false; });
  }

  // Serve fetch requests arriving from the worker.
  navigator.serviceWorker.addEventListener('message', function (event) {
    var msg = event.data;
    if (!msg || msg.type !== 'frphk:fetch') return;
    var port = event.ports && event.ports[0];
    var state = window.__frphkState;
    if (!state || !state.direct || !state.direct.ready) {
      if (port) port.postMessage({ ok: false, error: 'no direct channel' });
      return;
    }
    state.direct.fetch(msg.path, msg.range).then(function (res) {
      if (port) port.postMessage({ ok: true, id: msg.id, status: res.header.status,
        headers: res.header.headers, length: res.trailer ? res.trailer.sent : res.header.length,
        body: res.body, sha256: res.trailer ? res.trailer.sha256 : '' }, [res.body.buffer]);
    }).catch(function (err) {
      if (port) port.postMessage({ ok: false, error: String(err) });
    });
  });

  window.__frphkStart();
})();
