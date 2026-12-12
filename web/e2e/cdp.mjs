// Shared plumbing for the e2e check: a `vite preview` of the e2e build (which
// serves the mock API) and a headless Chrome driven over the DevTools
// protocol. Chrome always gets a fresh temporary profile; it never attaches
// to a browser the user is running.
import { spawn } from 'node:child_process';
import { mkdtempSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join, dirname } from 'node:path';
import { fileURLToPath } from 'node:url';

export const CHROME = process.env.CHROME_BIN || '/Applications/Google Chrome.app/Contents/MacOS/Google Chrome';
const WEB = join(dirname(fileURLToPath(import.meta.url)), '..');
export const sleep = ms => new Promise(r => setTimeout(r, ms));

function freePort(base) {
  return base + Math.floor(Math.random() * 2000);
}

export async function startPreview() {
  const port = freePort(41000);
  const proc = spawn(join(WEB, 'node_modules/.bin/vite'), ['preview', '--mode', 'e2e', '--host', '127.0.0.1', '--port', String(port), '--strictPort'], {
    cwd: WEB,
    stdio: ['ignore', 'pipe', 'pipe'],
  });
  let log = '';
  proc.stdout.on('data', d => (log += d));
  proc.stderr.on('data', d => (log += d));
  const url = `http://127.0.0.1:${port}`;
  for (let i = 0; i < 80; i++) {
    try {
      const r = await fetch(url + '/api/v1/status');
      if (r.ok) return { url, stop: () => stopProc(proc), log: () => log };
    } catch {
      // not up yet
    }
    await sleep(150);
  }
  stopProc(proc);
  throw new Error('vite preview did not start:\n' + log);
}

function stopProc(proc) {
  if (proc.exitCode == null && !proc.killed) proc.kill('SIGTERM');
}

export async function startChrome() {
  const profile = mkdtempSync(join(tmpdir(), 'tokendot-e2e-chrome-'));
  const port = freePort(9400);
  const proc = spawn(
    CHROME,
    [
      '--headless=new',
      '--disable-gpu',
      '--no-first-run',
      '--no-default-browser-check',
      '--disable-extensions',
      '--disable-background-networking',
      '--disable-sync',
      '--hide-scrollbars',
      `--remote-debugging-port=${port}`,
      `--user-data-dir=${profile}`,
      '--window-size=1320,820',
      'about:blank',
    ],
    { stdio: 'ignore' },
  );
  let ws;
  for (let i = 0; i < 60 && !ws; i++) {
    try {
      const list = await (await fetch(`http://127.0.0.1:${port}/json`)).json();
      const page = list.find(t => t.type === 'page');
      if (page) {
        const sock = new WebSocket(page.webSocketDebuggerUrl);
        await new Promise((res, rej) => {
          sock.onopen = res;
          sock.onerror = rej;
        });
        ws = sock;
      }
    } catch {
      // Chrome still starting
    }
    if (!ws) await sleep(200);
  }
  if (!ws) {
    proc.kill('SIGKILL');
    rmSync(profile, { recursive: true, force: true });
    throw new Error('could not connect to headless Chrome');
  }
  let id = 0;
  const pending = new Map();
  const errors = [];
  ws.onmessage = e => {
    const m = JSON.parse(e.data);
    if (m.id && pending.has(m.id)) {
      pending.get(m.id)(m.result ?? m);
      pending.delete(m.id);
    }
    if (m.method === 'Runtime.exceptionThrown') errors.push(m.params.exceptionDetails.exception?.description || m.params.exceptionDetails.text);
    if (m.method === 'Runtime.consoleAPICalled' && m.params.type === 'error') errors.push('console.error: ' + m.params.args.map(a => a.value ?? a.description).join(' '));
  };
  const send = (method, params = {}) =>
    new Promise(res => {
      const i = ++id;
      pending.set(i, res);
      ws.send(JSON.stringify({ id: i, method, params }));
    });
  const ev = async expr => {
    const r = await send('Runtime.evaluate', { expression: expr, returnByValue: true, awaitPromise: true });
    if (r.exceptionDetails) throw new Error('evaluate failed: ' + (r.exceptionDetails.exception?.description || r.exceptionDetails.text) + '\n  in: ' + expr);
    return r.result?.value;
  };
  const KEYS = { ArrowLeft: 37, ArrowRight: 39, Enter: 13, Escape: 27, Tab: 9, ' ': 32 };
  const key = async k => {
    await send('Input.dispatchKeyEvent', { type: 'keyDown', key: k, code: k === ' ' ? 'Space' : k, windowsVirtualKeyCode: KEYS[k] });
    await send('Input.dispatchKeyEvent', { type: 'keyUp', key: k, code: k === ' ' ? 'Space' : k, windowsVirtualKeyCode: KEYS[k] });
  };
  const mouse = (type, x, y) => send('Input.dispatchMouseEvent', { type, x, y, button: type === 'mouseMoved' ? 'none' : 'left', clickCount: 1 });
  const click = async (x, y) => {
    await mouse('mouseMoved', x, y);
    await mouse('mousePressed', x, y);
    await mouse('mouseReleased', x, y);
  };
  // clip: { x, y, width, height } in CSS pixels; beyond: capture past the viewport (a full page).
  const shot = async (path, { clip, beyond = false } = {}) => {
    const params = { format: 'png' };
    if (clip) params.clip = { ...clip, scale: 1 };
    if (beyond) params.captureBeyondViewport = true;
    writeFileSync(path, Buffer.from((await send('Page.captureScreenshot', params)).data, 'base64'));
  };
  const viewport = (width, height, { scale = 1, mobile = false } = {}) => send('Emulation.setDeviceMetricsOverride', { width, height, deviceScaleFactor: scale, mobile });
  const colorScheme = value => send('Emulation.setEmulatedMedia', { features: [{ name: 'prefers-color-scheme', value }] });
  const waitFor = async (expr, timeout = 5000) => {
    const end = Date.now() + timeout;
    while (Date.now() < end) {
      try {
        if (await ev(expr)) return true;
      } catch {
        // page navigating
      }
      await sleep(50);
    }
    return false;
  };
  // ready: an expression that is true once the page has rendered; the app's root by default.
  const navigate = async (url, ready = `!!document.getElementById('root')?.firstChild`) => {
    await send('Page.navigate', { url });
    await waitFor(`document.readyState === 'complete' && (${ready})`, 8000);
  };
  await send('Runtime.enable');
  await send('Page.enable');
  // Browser.close lets Chrome take its helper processes down with it; a bare
  // SIGKILL would leave renderers running for a while. Resolves once it exited.
  const stop = async () => {
    const exited = new Promise(res => (proc.exitCode != null ? res() : proc.once('exit', res)));
    try {
      await Promise.race([send('Browser.close'), sleep(1000)]);
    } catch {
      // socket already gone
    }
    await Promise.race([exited, sleep(3000)]);
    if (proc.exitCode == null) proc.kill('SIGKILL');
    try {
      ws.close();
    } catch {
      // already closed
    }
    await sleep(200);
    rmSync(profile, { recursive: true, force: true });
  };
  return { send, ev, key, mouse, click, shot, viewport, colorScheme, waitFor, navigate, errors, stop, profile };
}
