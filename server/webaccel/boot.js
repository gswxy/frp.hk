// FRP.HK smart direct. Loading this script never delays navigation.
(() => {
  'use strict';
  const sw = navigator.serviceWorker;
  const bots = /bot\b|crawler|spider|slurp|facebookexternalhit|ia_archiver/i;
  if (top !== self || !isSecureContext || !sw || !window.RTCPeerConnection ||
      !crypto.subtle || bots.test(navigator.userAgent) || window.__frphkState) return;

  const state = window.__frphkState = { mode: 'http', running: true };
  const prefix = '/.frphk/';
  const pending = new Map();
  const encoder = new TextEncoder();
  const decoder = new TextDecoder();
  const maxBytes = 32 * 1024 * 1024;
  let seq = 0;
  const direct = { ready: false };
  const abort = new AbortController();

  async function api(path, body) {
    const headers = {};
    if (direct.token) headers['X-FRPHK-Token'] = direct.token;
    if (body) headers['Content-Type'] = 'application/json';
    const response = await fetch(prefix + 'api/' + path, {
      method: path.startsWith('answer?') ? 'GET' : 'POST',
      body: body ? JSON.stringify(body) : undefined,
      headers, credentials: 'omit', cache: 'no-store', signal: abort.signal,
    });
    if (!response.ok) throw Error('Signaling failed (' + response.status + ')');
    return response.json();
  }

  function send(kind, msg) {
    const payload = encoder.encode(JSON.stringify(msg));
    if (payload.length > 8187) throw Error('Request too large');
    const bytes = new Uint8Array(5 + payload.length);
    bytes[0] = kind;
    new DataView(bytes.buffer).setUint32(1, payload.length);
    bytes.set(payload, 5);
    direct.dc.send(bytes);
  }

  function finish(id, error) {
    const entry = pending.get(id);
    if (!entry) return;
    pending.delete(id);
    clearTimeout(entry.timer);
    if (error) {
      if (direct.ready) {
        try { send(2, {id}); } catch { /* HTTP will take over. */ }
      }
      entry.port.postMessage({ok: false});
    }
    entry.port.close();
  }

  function fallback(reason) {
    if (!state.running) return;
    state.running = direct.ready = false;
    state.mode = 'http';
    state.error = String(reason);
    abort.abort();
    for (const id of pending.keys()) finish(id, true);
    if (direct.pc) direct.pc.close();
  }

  async function receive(event) {
    const data = new Uint8Array(event.data);
    if (data.length < 5 || new DataView(data.buffer).getUint32(1) !== data.length - 5) {
      throw Error('Invalid frame');
    }
    const kind = data[0];
    const payload = data.subarray(5);
    if (kind === 4) {
      const n = payload[0];
      if (!n || n > 64 || n + 1 >= payload.length) throw Error('Invalid chunk');
      const id = decoder.decode(payload.subarray(1, n + 1));
      const req = pending.get(id);
      if (!req) return;
      const chunk = payload.subarray(n + 1);
      req.size += chunk.length;
      if (!req.header || req.size > maxBytes) return finish(id, true);
      req.chunks.push(chunk);
      return;
    }
    const msg = JSON.parse(decoder.decode(payload));
    const req = pending.get(msg.id);
    if (!req) return;
    if (kind === 3) {
      if (msg.length > maxBytes || ![200,206].includes(msg.status)) return finish(msg.id, true);
      req.header = msg;
      return;
    }
    if (kind !== 5 || !req.header || req.size !== msg.sent ||
        (req.header.length >= 0 && req.header.length !== msg.sent)) return finish(msg.id, true);
    const body = new Uint8Array(req.size);
    let offset = 0;
    for (const chunk of req.chunks) { body.set(chunk, offset); offset += chunk.length; }
    const hash = await crypto.subtle.digest('SHA-256', body);
    const actual = Array.from(new Uint8Array(hash), b => b.toString(16).padStart(2, '0')).join('');
    if (!pending.has(msg.id)) return;
    if (actual !== msg.sha256) return finish(msg.id, true);
    req.port.postMessage({ok:true, status:req.header.status, headers:req.header.headers,
      sha256:actual, body}, [body.buffer]);
    finish(msg.id, false);
  }

  sw.addEventListener('message', event => {
    const port = event.ports[0];
    if (!port || event.data?.type !== 'frphk:fetch') return;
    if (!direct.ready || pending.size >= 6 || event.source !== sw.controller) {
      port.postMessage({ok:false});
      port.close();
      return;
    }
    const id = 'r' + (++seq);
    const timer = setTimeout(() => finish(id, true), 58000);
    pending.set(id, {port,timer,size:0,chunks:[]});
    port.onmessage = () => finish(id, true);
    try {
      send(1, {id,token:direct.token,method:'GET',path:event.data.path,range:event.data.range});
    } catch { finish(id, true); }
  });

  async function start() {
    const existing = await sw.getRegistration('/');
    if (existing && ![existing.active,existing.waiting,existing.installing].some(
      worker => worker?.scriptURL === location.origin + prefix + 'sw.js')) {
      throw Error('Existing site worker');
    }
    const session = await api('session');
    direct.token = session.token;
    const pc = direct.pc = new RTCPeerConnection({
      iceServers: session.stun ? [{urls:session.stun}] : []
    });
    const dc = direct.dc = pc.createDataChannel('frphk', {ordered:true});
    dc.binaryType = 'arraybuffer';
    dc.onmessage = event => receive(event).catch(fallback);
    dc.onclose = () => fallback('Channel closed');
    dc.onerror = () => fallback('Channel error');
    await pc.setLocalDescription(await pc.createOffer());
    await new Promise(resolve => {
      if (pc.iceGatheringState === 'complete') return resolve();
      const t = setTimeout(resolve,4000);
      pc.onicegatheringstatechange = () => {
        if (pc.iceGatheringState === 'complete') { clearTimeout(t); resolve(); }
      };
    });
    await api('offer',{sid:session.sid,sdp:JSON.stringify(pc.localDescription)});
    const result = await api('answer?sid=' + encodeURIComponent(session.sid));
    const answer = JSON.parse(result.sdp);
    if (answer.type !== 'answer') throw Error('Invalid answer');
    await pc.setRemoteDescription(answer);
    if (dc.readyState !== 'open') await new Promise((resolve,reject) => {
      const t = setTimeout(() => reject(Error('Channel timeout')),12000);
      dc.onopen = () => { clearTimeout(t); resolve(); };
    });
    if (!state.running) return;
    direct.ready = true;
    state.direct = direct;
    state.mode = 'direct';
    if (!existing) await sw.register(prefix + 'sw.js', {scope:'/'});
    await sw.ready;
    if (!sw.controller) await new Promise(resolve =>
      sw.addEventListener('controllerchange',resolve,{once:true}));
    if (state.running && sw.controller?.scriptURL === location.origin + prefix + 'sw.js') {
      state.mode = 'direct+worker';
      state.worker = true;
    }
  }
  const deadline = setTimeout(() => fallback('Negotiation timeout'),35000);
  window.addEventListener('pagehide',() => fallback('Page closed'),{once:true});
  start().catch(fallback).finally(() => clearTimeout(deadline));
})();
