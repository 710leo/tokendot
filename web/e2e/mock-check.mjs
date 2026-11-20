// 用无头 Chrome 的调试协议驱动样稿，检查交互是否真的可用
import { spawn } from 'node:child_process';
import { writeFileSync } from 'node:fs';
const [,, file, outDir, profile] = process.argv;
const port = 9333 + Math.floor(Math.random() * 500);
const chrome = spawn('/Applications/Google Chrome.app/Contents/MacOS/Google Chrome',
  ['--headless=new', '--disable-gpu', `--remote-debugging-port=${port}`, `--user-data-dir=${profile}`, '--window-size=1320,860', 'about:blank'], { stdio: 'ignore' });
const sleep = ms => new Promise(r => setTimeout(r, ms));
let ws, id = 0; const pending = new Map(); const errors = [];
async function connect() {
  for (let i = 0; i < 40; i++) {
    try {
      const list = await (await fetch(`http://127.0.0.1:${port}/json`)).json();
      const page = list.find(t => t.type === 'page');
      if (page) { ws = new WebSocket(page.webSocketDebuggerUrl); await new Promise((res, rej) => { ws.onopen = res; ws.onerror = rej; }); break; }
    } catch (e) {}
    await sleep(250);
  }
  ws.onmessage = ev => {
    const m = JSON.parse(ev.data);
    if (m.id && pending.has(m.id)) { pending.get(m.id)(m.result || m); pending.delete(m.id); }
    if (m.method === 'Runtime.exceptionThrown') errors.push(m.params.exceptionDetails.exception?.description || m.params.exceptionDetails.text);
    if (m.method === 'Runtime.consoleAPICalled' && m.params.type === 'error') errors.push('console.error: ' + m.params.args.map(a => a.value).join(' '));
  };
}
const send = (method, params = {}) => new Promise(res => { const i = ++id; pending.set(i, res); ws.send(JSON.stringify({ id: i, method, params })); });
const ev = async expr => (await send('Runtime.evaluate', { expression: expr, returnByValue: true, awaitPromise: true })).result?.value;
const shot = async name => writeFileSync(`${outDir}/${name}.png`, Buffer.from((await send('Page.captureScreenshot', { format: 'png' })).data, 'base64'));
const mouse = (type, x, y, extra = {}) => send('Input.dispatchMouseEvent', { type, x, y, button: 'left', clickCount: 1, ...extra });
const key = k => send('Input.dispatchKeyEvent', { type: 'keyDown', key: k, code: k, windowsVirtualKeyCode: { ArrowLeft: 37, ArrowRight: 39, Enter: 13 }[k] });
const out = [];
const check = (name, ok, detail = '') => out.push(`${ok ? 'PASS' : 'FAIL'}  ${name}${detail ? '  ' + detail : ''}`);
try {
  await connect();
  await send('Runtime.enable'); await send('Page.enable');
  await send('Page.navigate', { url: 'file://' + file + '?theme=light' }); await sleep(700);
  // 悬停
  const box = await ev(`(()=>{const r=document.querySelector('.chart svg').getBoundingClientRect();return [r.left,r.top,r.width,r.height]})()`);
  await mouse('mouseMoved', box[0] + box[2] * 0.62, box[1] + box[3] * 0.5); await sleep(150);
  check('悬停出现提示', await ev(`!document.querySelector('.tip').hidden`), await ev(`document.querySelector('.tip').innerText.replace(/\\n/g,' | ')`));
  await shot('hover');
  // 指标切换、分组、时间范围
  await ev(`document.querySelectorAll('.tile')[1].click()`); await sleep(100);
  check('点 Token 指标后地址和选中态更新', (await ev(`location.hash`)).includes('measure=token') && await ev(`document.querySelectorAll('.tile')[1].getAttribute('aria-pressed')`) === 'true');
  check('Token 指标下出现类型选择', await ev(`!!document.querySelector('select[aria-label="Token 类型"]')`));
  await ev(`(()=>{const s=document.querySelector('select[aria-label="Token 类型"]');s.value='tout';s.dispatchEvent(new Event('change'))})()`); await sleep(100);
  check('选“输出”后表头变化', (await ev(`document.querySelector('thead').innerText`)).includes('Token（输出）'));
  await ev(`[...document.querySelectorAll('.seg button')].find(b=>b.textContent==='90 天').click()`); await sleep(100);
  check('切到 90 天', (await ev(`document.querySelector('.sub').textContent`)).startsWith('8月22日'));
  await ev(`(()=>{const s=[...document.querySelectorAll('.field')].find(f=>f.textContent.startsWith('Agent')).querySelector('select');s.value='Codex';s.dispatchEvent(new Event('change'))})()`); await sleep(100);
  check('Agent 筛选为 Codex 后只剩一个模型', await ev(`document.querySelectorAll('tbody tr').length`) === 1, await ev(`document.querySelector('tbody').innerText.replace(/\\s+/g,' ')`));
  await ev(`(()=>{const s=[...document.querySelectorAll('.field')].find(f=>f.textContent.startsWith('来源')).querySelector('select');s.value='子代理';s.dispatchEvent(new Event('change'))})()`); await sleep(100);
  check('Codex + 子代理没有数据时显示空状态', await ev(`!!document.querySelector('.empty')`), await ev(`document.querySelector('.empty')?.textContent`));
  await shot('empty');
  // 刷新后状态保留
  await send('Page.reload'); await sleep(700);
  check('刷新后筛选保留', await ev(`!!document.querySelector('.empty')`) && (await ev(`location.hash`)).includes('agent=Codex'));
  // 键盘
  await send('Page.navigate', { url: 'file://' + file + '?theme=light#range=7' }); await sleep(400);
  await send('Page.reload'); await sleep(600);
  await ev(`document.querySelector('.chart svg').focus()`); await key('ArrowLeft'); await key('ArrowLeft'); await sleep(100);
  check('方向键移动后提示显示倒数第 2 天', (await ev(`document.querySelector('.tip-date').textContent`)).startsWith('11月18日'), await ev(`document.querySelector('.tip-date').textContent`));
  await key('Enter'); await sleep(150);
  check('回车下钻到会话并带日期', (await ev(`location.hash`)).includes('page=sessions') && await ev(`!!document.querySelector('.chip')`), await ev(`location.hash`));
  await ev(`document.querySelector('.chip button').click()`); await sleep(100);
  check('清除日期筛选', !(await ev(`location.hash`)).includes('day=') && await ev(`document.querySelectorAll('tbody tr').length`) > 20);
  // 发现
  await ev(`[...document.querySelectorAll('.nav button')].find(b=>b.dataset.page==='findings').click()`); await sleep(100);
  const before = await ev(`document.getElementById('nav-count').textContent`);
  await ev(`document.querySelector('.btn.primary').click()`); await sleep(100);
  check('采纳后新发现数减 1', before === '3' && await ev(`document.getElementById('nav-count').textContent`) === '2');
  await ev(`[...document.querySelectorAll('.btn.plain')].find(b=>b.textContent==='忽略').click()`); await sleep(100);
  check('忽略后进入“已忽略”并可恢复', (await ev(`document.getElementById('main').innerText`)).includes('已忽略') && await ev(`!![...document.querySelectorAll('.btn')].find(b=>b.textContent==='恢复')`));
  await ev(`document.querySelector('.snippet button').click()`); await sleep(100);
  check('复制按钮有反馈', await ev(`document.querySelector('.snippet button').textContent`) === '已复制');
  await shot('findings-after');
  // 外观
  await ev(`(()=>{const s=document.getElementById('theme');s.value='dark';s.dispatchEvent(new Event('change'))})()`); await sleep(100);
  check('切换深色', await ev(`getComputedStyle(document.body).backgroundColor`) === 'rgb(26, 26, 25)');
  // 托盘
  await ev(`[...document.querySelectorAll('.nav button')].find(b=>b.dataset.page==='tray').click()`); await sleep(100);
  await ev(`document.querySelector('.pop-link').click()`); await sleep(100);
  check('托盘面板的“新发现”跳到发现页', (await ev(`location.hash`)).includes('page=findings'));
  check('全程没有脚本错误', errors.length === 0, errors.join(' ; '));
} catch (e) { out.push('ERROR ' + e.stack); }
console.log(out.join('\n'));
chrome.kill();
process.exit(0);
