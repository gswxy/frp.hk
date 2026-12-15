// node browser.cjs http://test.localhost:8088/ EXPECTED_SHA256
const { chromium } = require('playwright');
const assert = require('node:assert/strict');
(async () => {
  const browser = await chromium.launch({
    executablePath: process.env.CHROME_BIN || undefined, headless: true,
    args:['--no-proxy-server','--disable-background-networking']
  });
  try {
    const page = await browser.newPage();
    const failures = [];
    page.on('pageerror', e => failures.push(e.message));
    page.on('response', r => {
      if (r.url().includes('/.frphk/')) console.log('signal',new URL(r.url()).pathname,r.status());
    });
    const response = await page.goto(process.argv[2], {waitUntil:'domcontentloaded'});
    assert.equal(response.status(),200);
    assert.equal(response.headers()['x-frphk-direct'],undefined);
    assert.ok((await page.content()).includes('/.frphk/boot.js'));
    assert.ok(await page.title());
    await page.waitForFunction(() => window.__frphkState?.mode==='direct+worker' ||
      window.__frphkState?.error, null, {timeout:40000});
    const state=await page.evaluate(()=>({mode:window.__frphkState.mode,error:window.__frphkState.error}));
    assert.equal(state.mode,'direct+worker',JSON.stringify(state));
    const read = (range='',path='/check.bin') => page.evaluate(async ({range,path})=>{
      const t=performance.now();
      const r=await fetch(path,{cache:'no-store',headers:range?{Range:range}:{}});
      const data=await r.arrayBuffer();
      const hash=Array.from(new Uint8Array(await crypto.subtle.digest('SHA-256',data)),
        b=>b.toString(16).padStart(2,'0')).join('');
      return {status:r.status,bytes:data.byteLength,hash,direct:r.headers.get('x-frphk-direct'),
        trailer:r.headers.get('x-frphk-sha256'),range:r.headers.get('content-range'),
        ms:Math.round(performance.now()-t)};
    },{range,path});
    const [full,part,second] = await Promise.all([read(),read('bytes=1024-2047'),read('bytes=2048-3071')]);
    console.log(JSON.stringify({state,full,part,second}));
    assert.equal(full.status,200);
    assert.equal(full.hash,process.argv[3]);
    for(const result of [full,part,second]) {
      assert.equal(result.direct,'1');
      assert.equal(result.hash,result.trailer);
    }
    assert.equal(part.status,206);
    assert.equal(part.bytes,1024);
    assert.equal(part.range,'bytes 1024-2047/'+full.bytes);
    assert.equal(second.range,'bytes 2048-3071/'+full.bytes);
    await page.waitForTimeout(3500);
    await page.evaluate(()=>window.__frphkState.direct.dc.close());
    await page.waitForFunction(()=>window.__frphkState.mode==='http');
    const fallback=await read();
    console.log(JSON.stringify({fallback,failures}));
    assert.equal(fallback.direct,null);
    assert.equal(fallback.hash,full.hash);
    assert.deepEqual(failures,[]);
  } finally { await browser.close(); }
})().catch(e=>{console.error(e.message);process.exitCode=1;});
