// Drives a headless Chromium to watch the city-view page while a scenario plays, and records what
// the page showed. Run inside the Playwright image (which has the browser and Node, and needs no
// npm packages: this talks to the browser over the DevTools protocol with what Node itself has).
//
//   node view-browser.mjs <page url> <output dir> <give up after seconds>
//
// It writes, into the output directory:
//   ready          once the page is connected to the stream
//   result.json    samples of the page's own counters over time, the attribution text, the first
//                  tile requests with their Referer, and what the best moment looked like
//   m1-view-live.png   a screenshot of the best moment (most lines, then orders, then couriers)
// and stops when a file called "stop" appears there.
import { spawn } from 'node:child_process';
import fs from 'node:fs';

const [pageUrl, out, giveUp] = process.argv.slice(2);
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

const root = '/ms-playwright';
const dir = fs.readdirSync(root).find((d) => d.startsWith('chromium-'));
if (!dir) throw new Error(`no chromium in ${root}: ${fs.readdirSync(root)}`);
const chrome = `${root}/${dir}/chrome-linux/chrome`;

const proc = spawn(chrome, [
  '--headless=new', '--no-sandbox', '--disable-dev-shm-usage', '--window-size=1280,800',
  '--use-gl=angle', '--use-angle=swiftshader', '--enable-unsafe-swiftshader', '--ignore-gpu-blocklist',
  '--remote-debugging-port=9222', '--user-data-dir=/tmp/view-profile', 'about:blank',
], { stdio: 'ignore' });
const stopChrome = () => { try { proc.kill('SIGKILL'); } catch { /* already gone */ } };
process.on('exit', stopChrome);

async function pageSocket() {
  for (let i = 0; i < 100; i++) {
    try {
      const list = await (await fetch('http://127.0.0.1:9222/json/list')).json();
      const page = list.find((t) => t.type === 'page');
      if (page) return page.webSocketDebuggerUrl;
    } catch { /* not up yet */ }
    await sleep(200);
  }
  throw new Error('the browser did not start');
}

const ws = new WebSocket(await pageSocket());
await new Promise((resolve, reject) => { ws.onopen = resolve; ws.onerror = reject; });
let nextId = 0;
const waiting = new Map();
const tiles = [];
let tileRequests = 0;
// What went wrong in the browser, kept for the evidence to print when the page is not live.
const problems = [];
const requestUrls = new Map();
const note = (kind, text) => { if (problems.length < 40) problems.push(`${new Date().toISOString().slice(11, 19)} ${kind}: ${String(text).slice(0, 300)}`); };
ws.onmessage = (m) => {
  const msg = JSON.parse(m.data);
  if (msg.id && waiting.has(msg.id)) {
    const { resolve, reject } = waiting.get(msg.id);
    waiting.delete(msg.id);
    msg.error ? reject(new Error(JSON.stringify(msg.error))) : resolve(msg.result);
  } else if (msg.method === 'Runtime.consoleAPICalled' && ['error', 'warning'].includes(msg.params.type)) {
    note('console.' + msg.params.type, msg.params.args.map((a) => a.value ?? a.description ?? '').join(' '));
  } else if (msg.method === 'Runtime.exceptionThrown') {
    const d = msg.params.exceptionDetails;
    note('exception', (d.exception && d.exception.description) || d.text);
  } else if (msg.method === 'Log.entryAdded' && ['error', 'warning'].includes(msg.params.entry.level)) {
    note('log.' + msg.params.entry.level, `${msg.params.entry.text} ${msg.params.entry.url || ''}`);
  } else if (msg.method === 'Network.loadingFailed') {
    note('request failed', `${msg.params.errorText} (${msg.params.type}) ${requestUrls.get(msg.params.requestId) || ''}`);
  } else if (msg.method === 'Network.responseReceived' && msg.params.response.status >= 400) {
    note('http ' + msg.params.response.status, msg.params.response.url);
  } else if (msg.method === 'Network.requestWillBeSent') {
    requestUrls.set(msg.params.requestId, msg.params.request.url);
    const { url, headers } = msg.params.request;
    if (/\/\d+\/\d+\/\d+\.png/.test(url)) {
      tileRequests++;
      if (tiles.length < 3) tiles.push({ url, referer: headers.Referer || headers.referer || null });
    }
  }
};
const send = (method, params = {}) => new Promise((resolve, reject) => {
  const id = ++nextId;
  waiting.set(id, { resolve, reject });
  ws.send(JSON.stringify({ id, method, params }));
});
const evaluate = async (expression) => {
  const r = await send('Runtime.evaluate', { expression, returnByValue: true });
  return r.result.value;
};

await send('Page.enable');
await send('Network.enable');
await send('Runtime.enable');
await send('Log.enable');
await send('Emulation.setDeviceMetricsOverride', { width: 1280, height: 800, deviceScaleFactor: 1, mobile: false });
await send('Page.navigate', { url: pageUrl });

const samples = [];
let best = { score: -1 };
const deadline = Date.now() + Number(giveUp) * 1000;
let announced = false;
while (Date.now() < deadline && !fs.existsSync(`${out}/stop`)) {
  await sleep(2000);
  const v = JSON.parse((await evaluate('JSON.stringify(window.__view || null)')) || 'null');
  if (!v) continue;
  samples.push({ at: Date.now(), ...v });
  if (!announced && v.connected) { fs.writeFileSync(`${out}/ready`, 'ok\n'); announced = true; }
  const score = v.drawn.lines * 1e6 + v.drawn.orders * 1e3 + v.drawn.couriers;
  if (v.mapReady && score > best.score) {
    const shot = await send('Page.captureScreenshot', { format: 'png' });
    fs.writeFileSync(`${out}/m1-view-live.png`, Buffer.from(shot.data, 'base64'));
    best = { score, drawn: v.drawn, at: Date.now() };
  }
}

const last = JSON.parse((await evaluate('JSON.stringify(window.__view || null)')) || 'null');
const page = await evaluate(`JSON.stringify({
  attribution: (document.querySelector('.maplibregl-ctrl-attrib') || {}).innerText || null,
  attributionVisible: !!document.querySelector('.maplibregl-ctrl-attrib') && !document.querySelector('.maplibregl-ctrl-attrib').classList.contains('maplibregl-compact'),
  canvas: !!document.querySelector('canvas.maplibregl-canvas'),
  status: (document.getElementById('status') || {}).textContent || null,
  maplibreLoaded: typeof maplibregl !== 'undefined',
  webgl: (() => { try { return !!document.createElement('canvas').getContext('webgl2') || !!document.createElement('canvas').getContext('webgl'); } catch (e) { return false; } })(),
})`);
fs.writeFileSync(`${out}/result.json`, JSON.stringify({ samples, last, page: JSON.parse(page), tiles, tileRequests, best, problems }, null, 1));
stopChrome();
process.exit(0);
