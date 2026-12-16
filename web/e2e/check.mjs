// End-to-end check of the built frontend against the mock API.
// Run with `pnpm e2e`, which builds first.
// Prints PASS/FAIL per check, saves screenshots, exits non-zero on any FAIL.
import { mkdirSync, readdirSync, rmSync } from 'node:fs';
import { join, dirname, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';
import { sleep, startChrome, startPreview } from './cdp.mjs';

const OUT = resolve(process.env.E2E_OUT || join(dirname(fileURLToPath(import.meta.url)), 'out'));
mkdirSync(OUT, { recursive: true });
for (const f of readdirSync(OUT)) if (f.endsWith('.png')) rmSync(join(OUT, f));

const results = [];
const check = (name, ok, detail = '') => {
  results.push({ name, ok: !!ok });
  console.log(`${ok ? 'PASS' : 'FAIL'}  ${name}${detail && !ok ? '  ' + detail : ''}`);
};

let preview, c;
try {
  preview = await startPreview();
  c = await startChrome();
  const base = preview.url;
  const { ev, key, mouse, click, waitFor, navigate, viewport, colorScheme } = c;
  const control = q => fetch(`${base}/__mock/control?${q}`).then(r => r.json());
  // Language and theme live on the server (the settings page) with local storage
  // bridging the first paint; set both so neither overrides the other.
  const setPrefs = async (theme, lang) => {
    await fetch(base + '/api/v1/settings', { method: 'PUT', body: JSON.stringify({ theme: theme === 'auto' ? '' : theme, language: lang === 'auto' ? '' : lang }) });
    await navigate(base + '/');
    await ev(`localStorage.setItem('tokendot.prefs', JSON.stringify({ theme: '${theme}', lang: '${lang}' }))`);
  };
  /** Changes language or theme the way a user does: on the settings page, then Save. */
  const viaSettings = async ({ theme, lang }) => {
    await navigate(base + '/#/settings');
    await waitFor(`!!document.querySelector('[data-testid="save-general"]')`);
    if (theme) await select('theme', theme);
    if (lang) await select('lang', lang);
    await ev(`document.querySelector('[data-testid="save-general"]').click()`);
    return waitFor(`!!document.querySelector('[data-section="general"] .save-ok')`);
  };
  const go = async hash => {
    await navigate(base + '/' + hash);
  };
  // Expected dates are computed in the page, because the mock is anchored to the real today.
  const zhDay = offset => `new Intl.DateTimeFormat('zh-CN',{month:'long',day:'numeric'}).format(new Date(new Date().getFullYear(),new Date().getMonth(),new Date().getDate()+(${offset})))`;
  const dayKey = offset => `(()=>{const d=new Date(new Date().getFullYear(),new Date().getMonth(),new Date().getDate()+(${offset}));return d.getFullYear()+'-'+String(d.getMonth()+1).padStart(2,'0')+'-'+String(d.getDate()).padStart(2,'0')})()`;
  // Opens the listbox the way a user does, which needs the trigger on screen: the menu closes itself when its trigger is out of view.
  const select = async (testId, value) => {
    const val = JSON.stringify(String(value));
    const findOpt = `[...document.querySelectorAll('[data-select-menu="${testId}"] [role="option"]')].find(o=>o.dataset.value===${val})`;
    await ev(`document.querySelector('[data-testid="${testId}"]').scrollIntoView({block:'nearest'})`);
    await ev(`document.querySelector('[data-testid="${testId}"]').click()`);
    await waitFor(`!!(${findOpt})`);
    return ev(`(()=>{const o=${findOpt};o.click();return true})()`);
  };
  const shot = name => c.shot(join(OUT, name + '.png'));
  const chartReady = `!!document.querySelector('.chart svg') && !document.querySelector('.stale')`;
  const tableKeys = `[...document.querySelectorAll('[data-testid="usage-table"] tbody tr')].map(r=>r.dataset.key)`;
  // Everything the cost section asked for has arrived before the timings are cleared.
  const costSettled = `!document.querySelector('.tile-value.sk') && !!document.querySelector('[data-testid="composition"] li') && !!document.querySelector('[data-block="cache"] .chart svg') && !!document.querySelector('[data-block="context"] .chart svg') && !!document.querySelector('[data-testid="usage-table"]') && !!document.querySelector('[data-testid="models-table"] tbody tr') && !!document.querySelector('[data-testid="result-bars"] li') && !!document.querySelector('[data-block="activity"] .chart svg') && !!document.querySelector('[data-block="limits"] .chart svg') && !document.querySelector('.stale') && !document.querySelector('[aria-busy="true"]')`;
  const speedSettled = `!document.querySelector('.tile-value.sk') && !!document.querySelector('[data-block="turns"] .chart svg') && !!document.querySelector('[data-block="time-parts"] .chart svg') && !!document.querySelector('[data-testid="speed-table"] tbody tr') && !!document.querySelector('[data-testid="span-table"] tbody tr') && !document.querySelector('.stale') && !document.querySelector('[aria-busy="true"]')`;
  const qualitySettled = `!document.querySelector('.tile-value.sk') && !!document.querySelector('[data-block="interrupts"] .chart svg') && !!document.querySelector('[data-testid="error-groups"] li') && !!document.querySelector('[data-testid="tool-health"] tbody tr') && !!document.querySelector('[data-testid="habit-unverified"]') && !!document.querySelector('[data-testid="pressure-compacted"]') && !document.querySelector('.stale') && !document.querySelector('[aria-busy="true"]')`;
  // The page's own request to an endpoint, made again from the page: the API's numbers for what is on screen.
  const apiOf = path => ev(`(async()=>{const u=performance.getEntriesByType('resource').map(e=>e.name).filter(n=>n.includes('/api/v1${path}?')).pop();return u?fetch(u).then(r=>r.json()):null})()`);
  // The page's formats, for comparing what it shows with the API's numbers.
  const fmtN = v => Math.round(v).toLocaleString('en-US');
  const usd = v => '$' + (Math.abs(v) >= 1000 ? fmtN(v) : v.toFixed(2));
  const secZh = ms => (ms < 9950 ? (Math.round(ms / 100) / 10).toFixed(1) : String(Math.round(ms / 1000))) + ' 秒';
  const latZh = ms => (ms < 999.5 ? Math.round(ms) + ' 毫秒' : secZh(ms));

  await control('reset=1');
  await viewport(1320, 820);
  await colorScheme('light');
  await setPrefs('light', 'zh');

  // ---- checks ported from the mockup ----
  await go('');
  await waitFor(chartReady);
  const box = await ev(`(()=>{const r=document.querySelector('.chart svg').getBoundingClientRect();return [r.left,r.top,r.width,r.height]})()`);
  await mouse('mouseMoved', box[0] + box[2] * 0.62, box[1] + box[3] * 0.5);
  check('悬停出现提示', await waitFor(`!!document.querySelector('.tip .tip-row')`), await ev(`document.querySelector('.tip')?.innerText`));
  await mouse('mouseMoved', 5, 5);

  // The cost block's unit and grouping sit in its own head, not in the filter row.
  const spendSeg = `[...document.querySelectorAll('[data-block="spend"] .block-head .seg button')]`;
  await ev(`${spendSeg}.find(b=>b.textContent==='费用').click()`);
  const toCost = await waitFor(`location.hash.includes('unit=cost') && document.querySelector('[data-block="spend"] h2')?.textContent === '费用' && (document.querySelector('[data-testid="usage-table"] th[aria-sort]')?.textContent || '').startsWith('费用') && !document.querySelector('.stale')`);
  check('用量图块默认是 Token，切到费用后地址、标题和排序列跟着变', toCost, `${await ev('location.hash')} ${await ev(`document.querySelector('[data-testid="usage-table"] th[aria-sort]')?.textContent`)}`);
  check('分组在费用图块的标题行里，不在筛选行', await ev(`!!document.querySelector('[data-block="spend"] .block-head [data-testid="group"]') && !document.querySelector('.filters [data-testid="group"]') && Number(document.querySelector('[data-block="spend"] [data-testid="group"]')?.dataset.optionCount) === 6`));
  await select('group', 'token_type');
  const byTokenType = `(()=>{const th=[...document.querySelectorAll('[data-testid="usage-table"] thead th')];const rows=[...document.querySelectorAll('[data-testid="usage-table"] tbody tr')];return {th:th.length, rows:rows.map(r=>r.querySelector('td').textContent.trim()), click:rows.some(r=>r.classList.contains('clickable')), legend:[...document.querySelectorAll('[data-block="spend"] .legend span')].length}})()`;
  const typeOk = await waitFor(`(()=>{const x=${byTokenType};return location.hash.includes('group=token_type') && x.th===3 && x.rows.length===4 && x.rows.includes('输入（未缓存）') && x.rows.includes('缓存读') && !x.click && x.legend===4 && !document.querySelector('.stale')})()`);
  check('按 Token 类型分组：表里只有名称、费用和 Token，四类翻译过的名字，行不能点', typeOk, JSON.stringify(await ev(byTokenType)));
  await select('group', 'model');
  await waitFor(`!location.hash.includes('group=') && !document.querySelector('.stale')`);

  await ev(`[...document.querySelectorAll('.seg button')].find(b=>b.textContent==='90 天').click()`);
  const want90 = await ev(zhDay(-89));
  check('切到 90 天', await waitFor(`document.querySelector('[data-testid="range-sub"]').textContent.startsWith(${JSON.stringify(want90)})`), await ev(`document.querySelector('[data-testid="range-sub"]').textContent + ' / want ' + ${JSON.stringify(want90)}`));

  await select('filter-agent', 'codex');
  const codexOnly = await waitFor(`(()=>{const k=${tableKeys};return location.hash.includes('agent=codex') && k.length>0 && k.every(x=>x.startsWith('gpt-')) && !document.querySelector('.stale')})()`);
  check('Agent 筛选为 Codex 后只剩 Codex 的模型', codexOnly, JSON.stringify(await ev(tableKeys)));

  await select('filter-origin', 'subagent');
  check('Codex + 子代理没有数据时显示空状态', await waitFor(`document.querySelector('[data-testid="empty"]')?.textContent==='所选条件下这段时间没有用量。'`), await ev(`document.querySelector('[data-testid="empty"]')?.textContent`));
  await c.shot(join(OUT, 'check-empty.png'));

  await c.send('Page.reload');
  await waitFor(`!!document.querySelector('[data-testid="empty"]')`, 6000);
  check('刷新后筛选保留', (await ev(`!!document.querySelector('[data-testid="empty"]')`)) && (await ev(`location.hash`)).includes('agent=codex'), await ev('location.hash'));

  await go('#/?range=7');
  await waitFor(chartReady);
  await ev(`document.querySelector('.chart svg').focus()`);
  await key('ArrowLeft');
  await key('ArrowLeft');
  const wantYesterday = await ev(zhDay(-1));
  check('方向键移动后提示显示倒数第 2 天', await waitFor(`document.querySelector('.tip-date')?.textContent.startsWith(${JSON.stringify(wantYesterday)})`), await ev(`document.querySelector('.tip-date')?.textContent`));
  await key('Enter');
  const yKey = await ev(dayKey(-1));
  check('回车下钻到会话并带日期', await waitFor(`location.hash.startsWith('#/sessions') && location.hash.includes('day=${yKey}') && !!document.querySelector('.chip')`), await ev('location.hash'));

  await waitFor(`document.querySelectorAll('[data-testid="sessions-table"] tbody tr').length > 0`);
  await ev(`document.querySelector('.chip button').click()`);
  check('清除日期筛选', await waitFor(`!location.hash.includes('day=') && document.querySelectorAll('[data-testid="sessions-table"] tbody tr').length > 20`), await ev('location.hash'));

  await viaSettings({ theme: 'dark' });
  check('切换深色', await waitFor(`getComputedStyle(document.body).backgroundColor === 'rgb(31, 30, 29)'`), await ev(`getComputedStyle(document.body).backgroundColor`));
  await viaSettings({ theme: 'auto' });
  await colorScheme('dark');
  const autoDark = await waitFor(`getComputedStyle(document.body).backgroundColor === 'rgb(31, 30, 29)'`);
  await colorScheme('light');
  const autoLight = await waitFor(`getComputedStyle(document.body).backgroundColor === 'rgb(250, 249, 245)'`);
  check('外观跟随系统', autoDark && autoLight);

  await go('#/popover');
  const popOk = await waitFor(`!!document.querySelector('[data-testid="limits"]')`);
  const pop = await ev(`(()=>{const p=document.querySelector('[data-testid="popover"]');return {w:p.getBoundingClientRect().width, nav:!!document.querySelector('.side'), items:document.querySelectorAll('.pop-item').length, head:document.querySelector('[data-testid="limits"] .lim-head').innerText.replace(/\\s+/g,' '), agents:[...document.querySelectorAll('[data-testid="limits"] .lim-agent-name')].map(n=>n.textContent), rows:[...document.querySelectorAll('[data-testid="limits"] .limit')].map(r=>r.querySelector('.limit-win [aria-hidden]').textContent+'|'+r.title)}})()`);
  check('托盘面板路由：340 宽、无导航、额度表（表头、agent 一行、窗口写 5h/7d，悬停是全称）', popOk && pop.w === 340 && !pop.nav && pop.head === '额度 已用 距重置' && pop.agents[0] === 'Codex' && pop.agents.includes('Claude Code') && pop.rows.some(r => r.startsWith('7d|Codex 周额度')) && pop.rows.some(r => r.startsWith('5h|Claude Code 5 小时额度')) && pop.rows.some(r => r.startsWith('7d|Claude Code 周额度')), JSON.stringify(pop));
  check('浏览器里没有壳时不显示菜单行', pop.items === 0, JSON.stringify(pop));
  // The tray is for usage: today's tokens and cost; comparisons, requests and errors are the main window's.
  const todayApi = await (await fetch(base + '/api/v1/today?tz=' + encodeURIComponent(await ev('Intl.DateTimeFormat().resolvedOptions().timeZone')))).json();
  const popHead = await ev(`(()=>({cost:document.querySelector('[data-testid="today-cost"] .pop-cost-v')?.textContent, extra:!!document.querySelector('[data-testid="popover"] [data-testid="baseline"],[data-testid="popover"] [data-testid="errors-row"]')}))()`);
  check('托盘面板只放用量：今天的 Token 和费用，不放对比、请求和错误数', popHead.cost === usd(todayApi.totals.cost_usd) && !popHead.extra, JSON.stringify(popHead));
  const models = await ev(`[...document.querySelectorAll('.pop-model')].map(r=>({key:r.dataset.key,text:r.innerText.replace(/\\s+/g,' '),title:r.title,dot:getComputedStyle(r.querySelector('.dot')).backgroundColor}))`);
  const otherDot = await ev(`getComputedStyle(document.documentElement).getPropertyValue('--s-other').trim()`);
  const last = models[models.length - 1];
  check(
    '托盘模型列表：去掉没有 Token 的模型，最多 5 个，其余并入灰色“其他”，每行只有 Token 数，费用在悬停提示里',
    models.length === 6 && last.key === 'other' && last.text.startsWith('其他') && models.every(m => m.key !== 'unknown' && / <?\d+(\.\d+)?[KMB]?$/.test(m.text) && !m.text.includes('$') && /(\$[\d,.]+ · 费用按 API 价格折算|无价格)$/.test(m.title)) && last.dot === 'rgb(179, 177, 168)' && otherDot === '#b3b1a8',
    JSON.stringify(models),
  );

  const { identifier } = await c.send('Page.addScriptToEvaluateOnNewDocument', {
    source: `window.__calls=[];window.__TOKENDOT_SHELL__={open(h){__calls.push(h?'open:'+h:'open')},quit(){__calls.push('quit')}};`,
  });
  // A hash-only navigation keeps the document; reload so the injected script runs.
  await c.send('Page.reload');
  await waitFor(`document.querySelectorAll('.pop-item').length === 3`);
  await ev(`[...document.querySelectorAll('.pop-item')].forEach(b=>b.click())`);
  check('托盘菜单行调用壳的方法（打开、分享今天和退出）', JSON.stringify(await ev('window.__calls')) === '["open","open:#/?range=today&share=today","quit"]', JSON.stringify(await ev('window.__calls')));
  await c.send('Page.removeScriptToEvaluateOnNewDocument', { identifier });

  // ---- new checks ----
  await viaSettings({ lang: 'en' });
  await go('');
  await waitFor(chartReady);
  const enOk = await waitFor(`document.querySelector('main h1')?.textContent === 'Stats' && document.documentElement.lang === 'en'`);
  check('语言切换到英文', enOk && (await ev(`document.querySelector('.tile-label').textContent`)) === 'Usage', await ev(`document.querySelector('main h1')?.textContent`));

  await viewport(880, 820);
  await waitFor(`!!document.querySelector('[data-block="context"] [data-testid="bands"]') && !!document.querySelector('[data-block="cache"] .chart svg') && !!document.querySelector('[data-block="activity"] .chart svg') && !document.querySelector('[aria-busy="true"]')`);
  await sleep(300);
  const overflow = `(()=>{const bad=[];for(const el of document.querySelectorAll('.tile-label,.tile-value,.tile-delta,.tile-sub,.seg button,.btn,.nav button,.chip,.filter-chip,.field,th,.legend span,.side-foot label,.block-head h2,.num-item,.comp-rows li > span,.band-label,.rebuild-nums,.block-note,.hbar-val,.hbar-sub,.share-line span,.err-kind,.err-count,.err-share,.finding-links a,.block-flag,.block-sentence,.band-sentence,.band-table td,.err-panel-head h3')){if(el.scrollWidth>el.clientWidth+1)bad.push((el.className||el.tagName)+': '+el.textContent.trim().slice(0,40))}for(const b of document.querySelectorAll('.stat-block')){if(b.scrollWidth>b.clientWidth+1)bad.push('block '+b.dataset.block+' is wider than its column')}if(document.documentElement.scrollWidth>innerWidth+1)bad.push('page scrolls sideways');return bad})()`;
  const ov1 = await ev(overflow);
  await c.shot(join(OUT, 'check-stats-880-en.png'));
  await go('#/sessions?day=' + (await ev(dayKey(-1))) + '&agent=claude-code');
  await waitFor(`!!document.querySelector('[data-testid="sessions-table"]')`);
  const ov2 = await ev(overflow);
  await go('#/status');
  await waitFor(`!!document.querySelector('[data-testid="reconcile-table"]')`);
  const ov3 = await ev(overflow);
  // The filter row with a custom range, and the table by day.
  await go(`#/?range=custom&from=${await ev(dayKey(-13))}&to=${await ev(dayKey(0))}&project=1&model=claude-opus-5-5&view=time`);
  await waitFor(`!!document.querySelector('[data-testid="bucket-table"]') && !document.querySelector('.stale')`);
  const ov4 = await ev(overflow);
  check('英文在 880 宽时按钮、表头、指标不溢出', ov1.length + ov2.length + ov3.length + ov4.length === 0, JSON.stringify([...ov1, ...ov2, ...ov3, ...ov4]));
  // The speed and quality sections, with an error group open and the habits' filter note showing.
  await go('#/?section=speed');
  await waitFor(speedSettled, 8000);
  await sleep(300);
  const ovSpeed = await ev(overflow);
  // The model speed table is the reason the speeds left the span table: all its columns show without scrolling.
  const speedWrap = await ev(`(()=>{const b=document.querySelector('[data-block="model-speed"]');const w=b.querySelector('.table-wrap');return {sw:w.scrollWidth, cw:w.clientWidth, head:[...w.querySelectorAll('th')].map(x=>x.textContent), rows:[...w.querySelectorAll('tbody tr')].map(r=>[r.dataset.model, r.querySelector('[data-col="ttft"]').textContent, r.querySelector('[data-col="ttft"]').title]), vals:[...w.querySelectorAll('.speed-val')].filter(e=>e.scrollWidth>e.clientWidth+1).length, cov:b.querySelector('[data-testid="speed-gen"] .num-sub').textContent, covTtft:b.querySelector('[data-testid="speed-ttft"] .num-sub').textContent}})()`);
  const enGpt = speedWrap.rows.filter(r => /^gpt-/.test(r[0]));
  check(
    '英文在 880 宽时模型速度的表四列都看得到，不用横向滚动；Codex 的行也有首 Token P50，悬停写出样本数，两个数后面各写自己的样本数',
    speedWrap.sw <= speedWrap.cw + 1 && speedWrap.head.join() === 'Model,Generation speed,First token P50,Sample' && speedWrap.rows.length >= 6 && speedWrap.vals === 0 &&
      enGpt.length >= 2 && enGpt.every(r => /^\d+(\.\d)? s$/.test(r[1]) && /^[\d,]+ requests have a time to first token$/.test(r[2])) &&
      /^[\d,]+ of [\d,]+ requests$/.test(speedWrap.cov) && /^[\d,]+ of [\d,]+ requests$/.test(speedWrap.covTtft),
    JSON.stringify(speedWrap),
  );
  await c.shot(join(OUT, 'check-stats-880-en-speed.png'));
  await go('#/?section=quality&origin=human');
  await waitFor(`${qualitySettled} && document.querySelectorAll('[data-testid="habits-filter"]').length === 2`, 8000);
  await ev(`document.querySelector('[data-testid="error-groups"] button').click()`);
  await waitFor(`document.querySelectorAll('[data-testid="error-panel"] .pop-err').length > 0`);
  await sleep(300);
  const ovQuality = await ev(overflow);
  await c.shot(join(OUT, 'check-stats-880-en-quality.png'));
  check('英文在 880 宽时效率和质量分区不溢出', ovSpeed.length + ovQuality.length === 0, JSON.stringify([...ovSpeed, ...ovQuality]));
  await viewport(1320, 820);
  await viaSettings({ lang: 'zh' });

  await go('#/sessions');
  await waitFor(`document.querySelectorAll('[data-testid="sessions-table"] tbody tr').length > 0`);
  check('会话列表首页 50 条', (await ev(`document.querySelectorAll('[data-testid="sessions-table"] tbody tr').length`)) === 50);
  await ev(`document.querySelector('[data-testid="load-more"]').click()`);
  check('加载更多', await waitFor(`document.querySelectorAll('[data-testid="sessions-table"] tbody tr').length > 50`), String(await ev(`document.querySelectorAll('[data-testid="sessions-table"] tbody tr').length`)));

  const rowId = await ev(`document.querySelector('tr[data-session-id]').dataset.sessionId`);
  const r = await ev(`(()=>{const e=document.querySelector('tr[data-session-id] td.name').getBoundingClientRect();return [e.left+20,e.top+e.height/2]})()`);
  await click(r[0], r[1]);
  const pageOpen = `!!document.querySelector('[data-testid="session-page"] .stat-strip') && document.querySelector('[data-testid="sessions-table"]').closest('[hidden]') !== null`;
  const opened = await waitFor(`${pageOpen} && location.hash.includes('session=')`);
  check('点击会话打开会话页，列表隐藏', opened && (await ev(`!!document.querySelector('.context-line') && document.querySelectorAll('[data-testid="session-page"] table').length >= 2`)), await ev('location.hash'));
  const texts = await waitFor(`document.querySelectorAll('[data-testid="turn-line"] .turn-msg.user').length > 0`);
  check('回合时间线显示提示和最后的回复', texts && (await ev(`document.querySelectorAll('[data-testid="turn-line"] .turn-item').length`)) === Math.min(50, await ev(`fetch('/api/v1/sessions/'+encodeURIComponent(${JSON.stringify(rowId)})).then(r=>r.json()).then(d=>d.turns.filter(t=>t.session_id===d.id).length)`)) && (await ev(`!!document.querySelector('[data-testid="turn-line"] .turn-msg.agent')`)));
  const clamped = await ev(`!!document.querySelector('.msg-text.clamped')`);
  await ev(`document.querySelector('.msg-foot .link-btn').click()`);
  check('长消息先折叠，展开后显示全文', clamped && (await waitFor(`document.querySelector('.msg-foot .link-btn').getAttribute('aria-expanded') === 'true' && !document.querySelector('.turn-item:nth-child(2) .msg-text.clamped')`)));
  await c.shot(join(OUT, 'check-session.png'));
  await c.send('Page.reload');
  check('刷新后会话页仍然打开', await waitFor(pageOpen, 6000));

  // A turn as a trace: its spans, then one span's content.
  await ev(`document.querySelector('.turn-open').click()`);
  const traceOpen = await waitFor(`!!document.querySelector('[data-testid="trace"] .trace-row') && location.hash.includes('turn=')`);
  check('点回合打开它的 span 列表', traceOpen && (await ev(`[...document.querySelectorAll('.trace-row .span-time')].every(e=>/秒|毫秒|–/.test(e.textContent))`)), await ev('location.hash'));
  // Without a span in the address, the first failed one, else the first.
  check('默认选中第一个失败的 span（没有失败的就选第一个）并显示内容', await waitFor(`document.querySelector('.trace-row[aria-selected="true"]') === (document.querySelector('.trace-row.failed') ?? document.querySelector('.trace-row')) && !!document.querySelector('[data-testid="span-detail"] .span-io')`));
  // The row below the selected one, read before the key moves the selection.
  const nextIdx = await ev(`[...document.querySelectorAll('.trace-row')].findIndex(r=>r.getAttribute('aria-selected')==='true') + 1`);
  const second = await ev(`document.querySelectorAll('.trace-row')[${nextIdx}].dataset.spanId`);
  await ev(`document.querySelector('.trace-list').focus()`);
  await key('ArrowDown');
  check('方向键移动选中的 span，地址跟着变', await waitFor(`location.hash.includes('span='+encodeURIComponent(${JSON.stringify(second)}).replace(/%3A/g,'%3A')) && document.querySelectorAll('.trace-row')[${nextIdx}].getAttribute('aria-selected') === 'true'`), await ev('location.hash'));
  const tool = await ev(`[...document.querySelectorAll('.trace-row')].find(r=>r.querySelector('.badge.tool'))?.dataset.spanId`);
  await ev(`document.querySelector('.trace-row[data-span-id="${tool}"]').click()`);
  check('工具调用显示输入和输出', await waitFor(`document.querySelectorAll('[data-testid="span-detail"] pre.io-text').length === 2`), tool);
  await ev(`document.querySelector('[data-testid="llm-only"]').click()`);
  check('只看模型请求时列表只剩模型请求', await waitFor(`[...document.querySelectorAll('.trace-row')].length > 0 && [...document.querySelectorAll('.trace-row')].every(r=>r.querySelector('.badge.llm'))`));
  await ev(`[...document.querySelectorAll('.trace-row')][0].click()`);
  check('模型请求说明输入是整段对话，不留空框', await waitFor(`document.querySelector('[data-testid="span-detail"] .span-io')?.textContent.includes('整段对话') && document.querySelectorAll('[data-testid="span-detail"] pre.io-text').length <= 1`));
  await c.shot(join(OUT, 'check-trace.png'));
  await key('Escape');
  check('Esc 从 span 列表回到会话页', await waitFor(`!location.hash.includes('turn=') && !!document.querySelector('[data-testid="turn-line"]')`));
  await key('Escape');
  const closed = await waitFor(`!location.hash.includes('session=') && !document.querySelector('[data-testid="session-page"]')`);
  await sleep(100);
  const focused = await ev(`document.activeElement?.dataset?.sessionId || document.activeElement?.tagName`);
  check('再按 Esc 回到列表，焦点回到那一行', closed && focused === rowId, `closed=${closed} focus=${focused} want=${rowId}`);

  // A turn far down a long session: back from it lands on that turn, not at the top.
  const long = await ev(`fetch('/api/v1/sessions?limit=200&from='+(Date.now()-90*864e5)+'&to='+Date.now()).then(r=>r.json()).then(p=>p.items.find(x=>x.turn_count>56).id)`);
  await go('#/sessions?range=90&session=' + encodeURIComponent(long));
  await waitFor(`!!document.querySelector('[data-testid="all-turns"]')`);
  await ev(`document.querySelector('[data-testid="all-turns"]').click()`);
  await waitFor(`document.querySelectorAll('[data-testid="turn-line"] .turn-item').length > 55`);
  const far = await ev(`(()=>{const it=document.querySelectorAll('[data-testid="turn-line"] .turn-item')[54];it.scrollIntoView({block:'center'});return it.dataset.turnId})()`);
  await sleep(100);
  const scrolled = await ev('window.scrollY');
  await ev(`document.querySelector('[data-turn-id="${far}"] .turn-open').click()`);
  await waitFor(`!!document.querySelector('[data-testid="trace"]') && window.scrollY === 0`);
  await key('Escape');
  const backFar = await waitFor(`!document.querySelector('[data-testid="trace"]') && document.activeElement?.closest('[data-turn-id]')?.dataset.turnId === ${JSON.stringify(far)}`);
  check('从靠后的回合返回时回到原来的位置，焦点在那个回合上', backFar && Math.abs((await ev('window.scrollY')) - scrolled) < 40 && (await ev(`document.querySelectorAll('[data-testid="turn-line"] .turn-item').length`)) > 55, `scroll ${scrolled} -> ${await ev('window.scrollY')}`);

  // Opening from a row by keyboard, then going back with the back link and with the browser.
  await go('#/sessions');
  await waitFor(`document.querySelectorAll('[data-testid="sessions-table"] tbody tr').length > 0 && !document.querySelector('[data-testid="session-page"]')`);
  await ev(`document.querySelector('tr[data-session-id]').focus()`);
  await key('Enter');
  await waitFor(pageOpen);
  await ev(`document.querySelector('[data-testid="back"]').click()`);
  check('键盘打开、返回链接回到列表', await waitFor(`!document.querySelector('[data-testid="session-page"]') && document.activeElement?.dataset?.sessionId === ${JSON.stringify(rowId)}`));
  // The reload above dropped the extra page of rows; load it again first.
  await ev(`document.querySelector('[data-testid="load-more"]').click()`);
  await waitFor(`document.querySelectorAll('[data-testid="sessions-table"] tbody tr').length > 50`);
  await ev(`document.querySelector('tr[data-session-id]').click()`);
  await waitFor(pageOpen);
  await c.send('Runtime.evaluate', { expression: 'history.back()' });
  check('浏览器后退回到列表，已加载的行还在', await waitFor(`!document.querySelector('[data-testid="session-page"]') && document.querySelectorAll('[data-testid="sessions-table"] tbody tr').length > 50`));

  // A Claude Code session older than 30 days: the transcript is gone.
  const old = await ev(`fetch('/api/v1/sessions?agent=claude-code&limit=1&from='+(Date.now()-60*864e5)+'&to='+(Date.now()-45*864e5)).then(r=>r.json()).then(p=>p.items[0].id)`);
  await go('#/sessions?range=90&agent=claude-code&session=' + encodeURIComponent(old));
  check('原始文件被删除时会话页说明，也说明看不到对话内容', await waitFor(`document.querySelector('[data-testid="raw-gone"]')?.textContent.includes('Claude Code') && document.querySelector('.session-section .sub')?.textContent.includes('已被删除') && !document.querySelector('.turn-msg')`), old);

  // A Claude Code model request with a time to first token shows it in the span detail; a tool call does not.
  const withTtft = await ev(`(async()=>{const j=u=>fetch(u).then(r=>r.json());const p=await j('/api/v1/sessions?agent=claude-code&limit=20&from='+(Date.now()-20*864e5)+'&to='+Date.now());for(const x of p.items){const d=await j('/api/v1/sessions/'+encodeURIComponent(x.id));for(const t of d.turns.slice(0,4)){const sp=await j('/api/v1/spans?turn='+encodeURIComponent(t.id));const s=sp.find(s=>s.type==='llm'&&s.ttft_ms!=null);const tool=sp.find(s=>s.type==='tool');if(s&&tool)return {session:x.id,turn:t.id,span:s.id,ttft:s.ttft_ms,tool:tool.id}}}return null})()`);
  await go(`#/sessions?session=${encodeURIComponent(withTtft.session)}&turn=${encodeURIComponent(withTtft.turn)}&span=${encodeURIComponent(withTtft.span)}`);
  const ttftShown = await waitFor(`document.querySelector('[data-testid="span-detail"] [data-testid="span-ttft"]')?.textContent === ${JSON.stringify('首 Token ' + latZh(withTtft.ttft))}`);
  await ev(`[...document.querySelectorAll('[data-testid="span-detail"] [role="tab"]')][1].click()`);
  const ttftFact = await waitFor(`[...document.querySelectorAll('[data-testid="span-detail"] .span-facts dt')].some(d=>d.textContent==='首 Token' && d.nextElementSibling.textContent===${JSON.stringify(latZh(withTtft.ttft))})`);
  await ev(`document.querySelector('.trace-row[data-span-id="${withTtft.tool}"]').click()`);
  const toolNone = await waitFor(`document.querySelector('[data-testid="span-detail"] h2')?.textContent !== '' && !!document.querySelector('[data-testid="span-detail"] .badge.tool') && !document.querySelector('[data-testid="span-ttft"]')`);
  check('trace 里模型请求的详情显示首 Token 时间（输入输出和详情两处），工具调用不显示', ttftShown && ttftFact && toolNone, JSON.stringify(withTtft));

  await go('');
  await waitFor(chartReady);
  await waitFor(`!!document.querySelector('[data-testid="scope-note"]')`);
  const note = await ev(`document.querySelector('[data-testid="scope-note"]')?.textContent || ''`);
  check('页头下说明 advisor 与未逐次记录的占比、无价格请求数', /含 advisor 调用 \$[\d,.]+（[\d.]+%）、未逐次记录的用量 \$[\d,.]+（[\d.]+%）/.test(note) && /另有 [\d,]+ 次请求/.test(note), note);
  check('Codex 不提供的值显示“–”，表头提示说明只有 Codex 记录', (await ev(`[...document.querySelectorAll('[data-testid="usage-table"] tbody tr')].some(r=>r.lastElementChild.textContent==='–')`)) && (await ev(`(document.querySelector('[data-testid="usage-table"] thead th:last-child [role="tooltip"]')?.textContent||'').includes('只有 Codex 记录')`)));

  const colorBefore = await ev(`getComputedStyle(document.querySelector('tr[data-key="gpt-6.1-sol"] .dot')).backgroundColor`);
  await select('filter-agent', 'codex');
  await waitFor(`(()=>{const k=${tableKeys};return k.length>0&&k.every(x=>x.startsWith('gpt-'))&&!document.querySelector('.stale')})()`);
  const colorAfter = await ev(`getComputedStyle(document.querySelector('tr[data-key="gpt-6.1-sol"] .dot')).backgroundColor`);
  await ev(`${spendSeg}.find(b=>b.textContent==='费用').click()`);
  await waitFor(`location.hash.includes('unit=cost') && !document.querySelector('.stale')`);
  const colorSorted = await ev(`getComputedStyle(document.querySelector('tr[data-key="gpt-6.1-sol"] .dot')).backgroundColor`);
  check('筛选和排序不改变分组颜色', colorBefore === colorAfter && colorAfter === colorSorted, `${colorBefore} / ${colorAfter} / ${colorSorted}`);
  await select('filter-agent', '');

  const dotOf = k => `(()=>{const d=document.querySelector('tr[data-key="${k}"] .dot');return d?getComputedStyle(d).backgroundColor:null})()`;
  await waitFor(`!document.querySelector('.stale') && !!document.querySelector('tr[data-key="claude-opus-5-5"]')`);
  const opusBefore = await ev(dotOf('claude-opus-5-5'));
  await select('group', 'project');
  const folded = await waitFor(`[...document.querySelectorAll('[data-block="spend"] .legend span')].some(s=>s.textContent==='其他') && document.querySelectorAll('[data-testid="usage-table"] tbody tr').length > 8`);
  check('按项目分组超过 8 个时出现“其他”', folded, await ev(`document.querySelector('[data-block="spend"] .legend')?.innerText`));
  await select('group', 'origin');
  await waitFor(`!document.querySelector('.stale') && !!document.querySelector('tr[data-key="human"]')`);
  await select('group', 'model');
  await waitFor(`!document.querySelector('.stale') && !!document.querySelector('tr[data-key="claude-opus-5-5"]')`);
  await sleep(200);
  const opusAfter = await ev(dotOf('claude-opus-5-5'));
  const legendDots = await ev(`[...document.querySelectorAll('[data-block="spend"] .legend .dot')].map(d=>getComputedStyle(d).backgroundColor)`);
  check('切换分组再切回后颜色不变、图例无重复色', opusBefore && opusBefore === opusAfter && new Set(legendDots).size === legendDots.length, `${opusBefore} / ${opusAfter} / ${legendDots}`);

  // Latency, in the speed section: spans by type and by name, with the turns below them.
  await go('#/?section=speed');
  check('延迟用折线', await waitFor(`document.querySelectorAll('[data-block="latency"] .chart svg path[fill="none"]').length >= 2`));
  const spanKeys = `[...document.querySelectorAll('[data-testid="span-table"] tbody tr')].map(r=>r.dataset.key)`;
  await waitFor(`!!document.querySelector('[data-testid="span-table"] tbody tr')`);
  const byType = await ev(spanKeys);
  check('延迟表按 span 类型列出，底部是回合', byType.includes('llm') && byType.includes('tool:exec') && (await ev(`!!document.querySelector('[data-testid="span-table"] tfoot tr[data-key="turn"]')`)) && !(await ev(`!!document.querySelector('[data-testid="usage-table"]')`)), String(byType));
  await waitFor(`!!document.querySelector('.tile[data-section="speed"] .tile-value') && !document.querySelector('.tile-value.sk')`);
  const speedHead = await ev(`(()=>{const t=document.querySelector('.tile[data-section="speed"]');return {v:t.querySelector('.tile-value').textContent, vs:t.querySelector('.sr-only')?.textContent||'', sub:t.querySelector('.tile-sub').firstChild.textContent, pressed:t.getAttribute('aria-pressed'), title:document.querySelector('[data-block="latency"] h2').textContent}})()`);
  check('效率分区：分区头是回合耗时 P50 和 P90，图块标题是“各步骤的耗时”', /秒|分/.test(speedHead.v) && /^对比前 30 天|无法对比/.test(speedHead.vs) && /^回合耗时 P50 · P90 .*(秒|分)/.test(speedHead.sub) && speedHead.pressed === 'true' && speedHead.title === '各步骤的耗时', JSON.stringify(speedHead));
  await select('span-by', 'name');
  check('按名称时列出具体的模型和工具', (await waitFor(`${spanKeys}.includes('llm:claude-opus-5-5') && ${spanKeys}.includes('tool:Bash')`)) && (await ev(`location.hash.includes('by=name')`)), String(await ev(spanKeys)));
  await select('span-stat', 'p99');
  // The turn time block above has a chart title of its own.
  check('切换分位数后图的标题跟着变', await waitFor(`document.querySelector('[data-block="latency"] .chart-title').textContent.includes('P99') && !document.querySelector('.stale')`), await ev(`document.querySelector('[data-block="latency"] .chart-title').textContent`));
  // Links saved with a measure land in the section that now holds it.
  const oldLinks = [];
  for (const [m, section, unit] of [['turn_p50', 'speed', 'cost'], ['latency', 'speed', 'cost'], ['errors', 'quality', 'cost'], ['tokens', 'cost', 'tokens'], ['cost', 'cost', 'cost']]) {
    await go('#/?measure=' + m);
    const block = section === 'cost' ? 'spend' : section === 'speed' ? 'latency' : 'errors';
    const unitOk = section !== 'cost' || `document.querySelector('[data-block="spend"] .block-head .seg button[aria-pressed="true"]')?.textContent === '${unit === 'tokens' ? 'Token' : '费用'}'`;
    oldLinks.push([m, await waitFor(`document.querySelector('.tile[data-section="${section}"]')?.getAttribute('aria-pressed') === 'true' && !!document.querySelector('[data-block="${block}"]') && ${unitOk}`)]);
  }
  check('旧的 measure= 链接打开对应的分区（tokens 打开用量分区的 Token，cost 打开费用）', oldLinks.every(x => x[1]), JSON.stringify(oldLinks));

  // ---- statistics page: sections, heads and the cost section's blocks ----
  await go('');
  await waitFor(costSettled, 8000);
  await sleep(200);
  await ev('performance.clearResourceTimings()');
  await ev(`document.querySelector('.tile[data-section="quality"]').click()`);
  const toQuality = await waitFor(`location.hash === '#/?section=quality' && document.querySelector('.tile[data-section="quality"]').getAttribute('aria-pressed') === 'true' && ${qualitySettled} && !document.querySelector('[data-block="cache"]')`, 8000);
  const qualityNames = await ev(`performance.getEntriesByType('resource').map(e=>e.name)`);
  await c.send('Page.reload');
  const keptQuality = await waitFor(`document.querySelector('.tile[data-section="quality"]')?.getAttribute('aria-pressed') === 'true' && !!document.querySelector('[data-testid="error-groups"] li')`, 6000);
  check('点分区头切换分区，地址更新，刷新后仍在这个分区', toQuality && keptQuality, await ev('location.hash'));
  check(
    '只取当前分区的数据',
    // The tool rows the cost section loaded are the same request, so they are not fetched again.
    ['/stats/turns?', '/stats/errors?', '/stats/habits?'].every(p => qualityNames.some(n => n.includes(p))) && !qualityNames.some(n => /\/stats\/(cache|context|models|output)|group=token_type|\/usage\/spans|\/usage\/series/.test(n)),
    JSON.stringify(qualityNames.map(n => n.replace(/^.*\/api\/v1/, '').slice(0, 60))),
  );

  // Each section's blocks, in order; the quality section has no group select any more.
  const blockOrder = `[...document.querySelectorAll('[data-section-blocks] > .stat-block')].map(b=>b.dataset.block).join()`;
  const orders = [];
  for (const [section, want] of [['cost', 'spend,limits,limit-yield,composition,cache,context,models,tool-results,activity'], ['speed', 'turns,time-parts,model-speed,latency'], ['quality', 'interrupts,errors,tool-health,habits,pressure']]) {
    await go('#/?section=' + section + '&group=token_type');
    orders.push([section, await waitFor(`${blockOrder} === '${want}'`), await ev(blockOrder)]);
  }
  check('三个分区的图块和顺序；质量分区没有分组下拉', orders.every(o => o[1]) && !(await ev(`!!document.querySelector('[data-section-blocks="quality"] [data-testid="group"]')`)), JSON.stringify(orders));

  await go('');
  await waitFor(`[...document.querySelectorAll('.tile .tile-value')].every(e=>e.textContent && !e.classList.contains('sk')) && !!document.querySelector('[data-testid="composition"] li') && !!document.querySelector('[data-block="cache"] .chart svg') && !!document.querySelector('[data-block="context"] [data-testid="bands"]') && !document.querySelector('.stale')`, 8000);
  const heads = await ev(`[...document.querySelectorAll('.tile')].map(t=>({s:t.dataset.section, v:t.querySelector('.tile-value').textContent, d:t.querySelector('.tile-delta').textContent, vs:t.querySelector('.sr-only')?.textContent||'', tone:t.querySelector('.tile-delta b')?.className ?? null, sub:t.querySelector('.tile-sub').firstChild.textContent}))`);
  check(
    '三个分区头：主数字带对比，副数字；用量的对比不上色，打断率按百分点',
    heads.length === 3 && heads.map(h => h.s).join() === 'cost,speed,quality' &&
      /^\d+(\.\d+)?[KMB]?$/.test(heads[0].v) && /^[+−×]\d|新增|持平/.test(heads[0].d) && /^对比前 30 天（.+ 至 .+）：[\d.]+[KMB]?$/.test(heads[0].vs) && heads[0].tone === '' && /^Token 用量 · 费用 \$[\d,.]+$/.test(heads[0].sub) &&
      /秒|分/.test(heads[1].v) && heads[1].sub.startsWith('回合耗时 P50 · P90 ') &&
      /^\d+\.\d%$/.test(heads[2].v) && /个百分点|持平/.test(heads[2].d) && /^被打断的回合 · 工具失败 \d+\.\d%$/.test(heads[2].sub),
    JSON.stringify(heads),
  );

  const comp = await ev(`(()=>{const li=[...document.querySelectorAll('[data-testid="composition"] li')];const n=s=>Number(s.replace(/[^0-9.]/g,''));return {keys:li.map(l=>l.dataset.key), pct:li.map(l=>parseFloat(l.querySelector('.comp-pct').textContent)), amt:li.map(l=>n(l.querySelector('.comp-val').textContent)), look:li.map(l=>l.querySelector('.comp-look')?.textContent||''), segs:document.querySelectorAll('[data-testid="composition-bar"] i').length, head:n(document.querySelector('.tile[data-section="cost"] .tile-sub').firstChild.textContent.split('$')[1])}})()`);
  const sumOf = xs => xs.reduce((a, x) => a + x, 0);
  // The API's own numbers: the four classes add up to the cost of the same query.
  const apiSum = await ev(`(async()=>{const u=new URL(performance.getEntriesByType('resource').map(e=>e.name).filter(n=>n.includes('/api/v1/usage/summary')).pop());const s=await fetch(u).then(r=>r.json());u.pathname=u.pathname.replace('summary','table');u.searchParams.set('group','token_type');const rows=await fetch(u).then(r=>r.json());return [s.current.cost_usd, rows.reduce((a,r)=>a+r.cost_usd,0)]})()`);
  check(
    '费用构成：四段占比条，占比相加 100%，金额相加等于费用分区头，各行指向该看的图块',
    comp.keys.length === 4 && comp.segs === 4 && Math.round(sumOf(comp.pct) * 10) === 1000 && Math.abs(sumOf(comp.amt) - comp.head) <= 2 &&
      Math.abs(apiSum[0] - apiSum[1]) < 1e-6 && comp.look[comp.keys.indexOf('output')] === '看模型和思考强度' && comp.look[comp.keys.indexOf('cache_read')] === '看上下文' && comp.look[comp.keys.indexOf('cache_write')] === '看缓存',
    JSON.stringify({ comp, apiSum }),
  );

  const cache = await ev(`(()=>{const b=document.querySelector('[data-block="cache"]');return {hit:b.querySelector('[data-testid="hit-rate"] .num-value')?.textContent, extra:b.querySelector('[data-testid="rebuild-extra"]')?.textContent, line:b.querySelectorAll('.chart svg path[fill="none"]').length, ticks:[...b.querySelectorAll('.chart svg .axis-text')].map(t=>t.textContent).filter(x=>x.endsWith('%')), bottom:b.querySelector('.chart svg g[opacity] path')?.getAttribute('fill'), causes:[...b.querySelectorAll('[data-testid="cause-legend"] [data-cause]')].map(x=>x.dataset.cause+':'+x.textContent), sessions:[...b.querySelectorAll('[data-testid="rebuild-sessions"] li')].map(l=>l.innerText.replace(/\s+/g,' '))}})()`);
  check(
    '缓存：命中率和对比、重建多花的钱和占比；命中率轴不从 0 开始；没命中的费用按原因堆叠，正常追加在最下面；列出重建最多的会话',
    /^\d+\.\d%$/.test(cache.hit) && /^重建多花 \$[\d,.]+，占费用 \d+(\.\d)?%$/.test(cache.extra) && cache.line === 1 && cache.ticks.length >= 3 && parseFloat(cache.ticks[cache.ticks.length - 1]) > 0 && parseFloat(cache.ticks[0]) >= 50 &&
      cache.bottom === 'var(--miss-append)' && cache.causes.map(x => x.split(':')[0]).join() === 'append,start,rebuild_idle_long,rebuild_idle_short,rebuild_other' &&
      cache.causes[2].includes('空闲 1 小时以上后重建') && cache.sessions.length === 3 && cache.sessions.every(x => /\d+ 次重建 · 多花 \$[\d.]+/.test(x)),
    JSON.stringify(cache),
  );
  await waitFor(`document.querySelectorAll('[data-block="context"] .chart svg path[fill="none"]').length === 2`);
  const ctx = await ev(`(()=>{const b=document.querySelector('[data-block="context"]');return {p50:b.querySelector('[data-testid="context-p50"] .num-value')?.textContent, lines:b.querySelectorAll('.chart svg path[fill="none"]').length, dashed:b.querySelectorAll('.chart svg path[stroke-dasharray]').length, req:b.querySelectorAll('[data-testid="bands-requests"] i').length, cost:b.querySelectorAll('[data-testid="bands-cost"] i').length, bands:[...b.querySelectorAll('.band-table thead th')].slice(1).map(x=>x.textContent), sentence:b.querySelector('[data-testid="band-sentence"]')?.textContent, start:b.querySelector('[data-testid="start-context"]')?.textContent || ''}})()`);
  check(
    '上下文：P50 和虚线的 P90 两条线，请求数和费用两条五档占比条，一句结论，会话起步的输入',
    /^\d+(\.\d)?K$/.test(ctx.p50) && ctx.lines === 2 && ctx.dashed === 1 && ctx.req === 5 && ctx.cost === 5 && ctx.bands.join() === '<50K,50K–100K,100K–200K,200K–400K,≥400K' &&
      /^输入 200K 以上的请求占 \d+%，占费用的 \d+%。$/.test(ctx.sentence) && /^会话起步的输入：Claude Code [\d.]+K · Codex [\d.]+K。/.test(ctx.start),
    JSON.stringify(ctx),
  );
  // Time to first token per band: the API's medians, "–" where a band has none, and one sentence comparing the largest band with the smallest.
  const ctxApi = await apiOf('/stats/context');
  const ttftRow = `(()=>{const b=document.querySelector('[data-block="context"]');const r=b.querySelector('[data-testid="bands-ttft"]');return {label:r?.children[0].textContent, cells:r?[...r.children].slice(1).map(td=>td.textContent):[], sentence:b.querySelector('[data-testid="ttft-sentence"]')?.textContent ?? null, note:b.querySelector('.block-note').textContent}})()`;
  const ttft = await ev(ttftRow);
  const timedBands = (ctxApi?.bands ?? []).filter(b => b.ttft_timed >= 20);
  check(
    '上下文：分档表第三行是首 Token 中位数，等于接口；一句话比较最大和最小的一档',
    ttft.label === '首 Token P50' && ttft.cells.join() === ctxApi.bands.map(b => (b.ttft_timed > 0 ? secZh(b.ttft_p50_ms) : '–')).join() && timedBands.length >= 2 &&
      ttft.sentence === `输入 400K 以上的请求，首 Token 中位数 ${secZh(timedBands.at(-1).ttft_p50_ms)}；50K 以下 ${secZh(timedBands[0].ttft_p50_ms)}。` &&
      timedBands.at(-1).ttft_p50_ms > timedBands[0].ttft_p50_ms && ttft.note.includes('Claude Code 和 Codex 从本地记录推算'),
    JSON.stringify({ ttft, bands: ctxApi?.bands }),
  );

  const rebuild = await ev(`(()=>{const a=document.querySelector('[data-rebuild-session]');a.scrollIntoView({block:'center'});const r=a.getBoundingClientRect();return {id:a.dataset.rebuildSession,x:r.left+r.width/2,y:r.top+r.height/2}})()`);
  await click(rebuild.x, rebuild.y);
  const rebuildOpen = await waitFor(`!!document.querySelector('[data-testid="session-page"] .stat-strip') && location.hash.includes('session=') && !location.hash.startsWith('#/sessions')`);
  await key('Escape');
  const rebuildBack = await waitFor(`!document.querySelector('[data-testid="session-page"]') && document.activeElement?.dataset?.rebuildSession === ${JSON.stringify(rebuild.id)}`);
  // The charts were hidden behind the session page; they draw again once it closes.
  const chartsBack = await waitFor(`document.querySelectorAll('[data-block="context"] .chart svg path[fill="none"]').length === 2 && !!document.querySelector('[data-block="cache"] .chart svg')`);
  check('重建最多的会话：点标题打开会话页，返回后焦点回到链接，图还在', rebuildOpen && rebuildBack && chartsBack, `${rebuildOpen} ${rebuildBack} ${chartsBack} ${await ev('location.hash')}`);

  await go('#/?group=effort');
  const byEffort = `(()=>{const rows=[...document.querySelectorAll('[data-testid="usage-table"] tbody tr')];const th=[...document.querySelectorAll('[data-testid="usage-table"] thead th')].map(x=>x.textContent);return {th, rows:rows.map(r=>r.dataset.key+'='+r.querySelector('td').textContent.trim()), click:rows.some(r=>r.classList.contains('clickable'))}})()`;
  const effortOk = await waitFor(`(()=>{const x=${byEffort};return x.rows.includes('=未记录') && x.rows.includes('xhigh=xhigh') && !x.click && x.th[0]==='思考强度' && !x.th.some(h=>h.includes('错误数')||h.includes('首 Token')) && !document.querySelector('.stale') && !document.querySelector('.error-block')})()`);
  check('按思考强度分组：没有记录的叫“未记录”，行不能点，没有错误数和首 Token 列', effortOk, JSON.stringify(await ev(byEffort)));

  await ev('performance.clearResourceTimings()');
  await select('filter-project', '1');
  await waitFor(`location.hash.includes('project=1') && !document.querySelector('.stale') && !document.querySelector('[aria-busy="true"]')`);
  const statsReq = await ev(`['/stats/heads?','/stats/cache?','/stats/context?','/stats/models?','measure=tokens&group=agent&bucket=day','/stats/tools?','group=token_type'].map(p=>[p, performance.getEntriesByType('resource').some(e=>e.name.includes(p)&&e.name.includes('project_id=1'))])`);
  check('筛选（项目）带到统计接口的请求里', statsReq.every(x => x[1]), JSON.stringify(statsReq));
  // Only weekly quota is drawn, even though the mock returns a five-hour window too.
  const quotaBlock = '[data-block="limits"]';
  await waitFor(`document.querySelectorAll('${quotaBlock} .chart svg path[fill="none"]').length === 2`);
  const limits = await ev(`(()=>{const b=document.querySelector('${quotaBlock}');return {lines:b.querySelectorAll('.chart svg path[fill="none"]').length, nums:[...b.querySelectorAll('.quota-summary li')].map(n=>n.dataset.testid), flag:!!b.querySelector('[data-testid="limits-filter"]'), since:b.querySelector('[data-testid="limit-used-claude-code:10080"] .quota-since')?.textContent||'', project:performance.getEntriesByType('resource').some(e=>e.name.includes('/stats/limits?')&&e.name.includes('project_id'))}})()`);
  check('周额度图块只画周额度，按 Agent 筛选并标注 Claude Code 的读数起点',
    limits.lines === 2 && limits.nums.join() === 'limit-used-claude-code:10080,limit-used-codex:10080' && limits.flag && limits.since.startsWith('读数始于') && !limits.project,
    JSON.stringify(limits));
  const quotaViews = `document.querySelectorAll('${quotaBlock} .block-head .seg button')`;
  await ev(`${quotaViews}[1].click()`);
  const quotaCumulative = await waitFor(`location.hash.includes('limitView=cumulative') && !!document.querySelector('${quotaBlock} svg[aria-label^="累计消耗"]')`);
  await ev(`${quotaViews}[0].click()`);
  const quotaPeriod = await waitFor(`!location.hash.includes('limitView=') && !!document.querySelector('${quotaBlock} svg[aria-label^="时段消耗"]')`);
  check('周额度图块可切换累计消耗并返回时段消耗', quotaCumulative && quotaPeriod);

  // ---- statistics page, phase 2: the cost section's models and tool results ----
  // apiOf reads the page's latest request from the resource timings, which hold a limited number of entries.
  await ev('performance.clearResourceTimings()');
  await go('');
  await waitFor(costSettled, 8000);
  const modelsApi = await apiOf('/stats/models');
  const mdl = await ev(`(()=>{const b=document.querySelector('[data-block="models"]');const rows=[...b.querySelectorAll('[data-testid="models-table"] tbody tr')];return {rows:rows.map(r=>r.dataset.model+'|'+r.dataset.effort), sentence:b.querySelector('[data-testid="effort-sentence"]')?.textContent||'', all:b.querySelector('[data-testid="models-all"]')?.textContent||'', links:[...b.querySelectorAll('[data-finding-link]')].map(a=>a.dataset.findingLink), dot:getComputedStyle(b.querySelector('tr[data-model="claude-opus-5-5"] .dot')).backgroundColor, spendDot:getComputedStyle(document.querySelector('[data-testid="usage-table"] tr[data-key="claude-opus-5-5"] .dot')).backgroundColor}})()`);
  // The sentence from the API's rows: within the costliest model that has two efforts with 20 priced requests or more,
  // its highest effort and that effort's share of the model's cost.
  const effortOrder = ['minimal', 'low', 'medium', 'high', 'xhigh', 'max'];
  const byModel = {};
  for (const r of modelsApi) {
    const m = (byModel[r.model] ??= { cost: 0, tiers: {} });
    m.cost += r.cost_usd;
    if (effortOrder.includes(r.effort)) (m.tiers[r.effort] ??= { cost: 0, priced: 0 }), (m.tiers[r.effort].cost += r.cost_usd), (m.tiers[r.effort].priced += r.requests - r.unpriced);
  }
  const [sentModel, sentM] = Object.entries(byModel).filter(([, m]) => m.cost > 0 && effortOrder.filter(e => (m.tiers[e]?.priced ?? 0) >= 20).length >= 2).sort((a, b) => b[1].cost - a[1].cost)[0];
  const topEffort = effortOrder.filter(e => (sentM.tiers[e]?.priced ?? 0) >= 20).at(-1);
  const topShare = Math.round((sentM.tiers[topEffort].cost / sentM.cost) * 100) + '%';
  check(
    '模型和思考强度：按费用排的前 10 行，颜色和费用图一致，一句算出来的结论，“显示全部”，相关发现两条',
    mdl.rows.join() === modelsApi.slice(0, 10).map(r => r.model + '|' + r.effort).join() && mdl.dot === mdl.spendDot &&
      mdl.sentence.startsWith(`${sentModel} 在思考强度 ${topEffort} 时每次请求平均 $`) && mdl.sentence.endsWith(`${topEffort} 占这个模型费用的 ${topShare}。`) &&
      mdl.all === `显示全部 ${modelsApi.length} 个` && mdl.links.join() === 'premium_readonly,advisor_cost',
    JSON.stringify({ mdl, sentModel, topEffort, topShare }),
  );
  await ev(`document.querySelector('[data-testid="models-all"]').click()`);
  check('点“显示全部”列出全部组合，没有记录思考强度的写“未记录”', await waitFor(`document.querySelectorAll('[data-testid="models-table"] tbody tr').length === ${modelsApi.length} && [...document.querySelectorAll('[data-testid="models-table"] tbody tr')].some(r=>r.dataset.effort==='' && r.children[1].textContent==='未记录')`));
  const toolsApi = await apiOf('/stats/tools');
  const toolResults = await ev(`(()=>{const b=document.querySelector('[data-block="tool-results"]');return {bars:[...b.querySelectorAll('[data-testid="result-bars"] li')].map(l=>l.dataset.agent+':'+l.dataset.tool), large:Number(b.querySelector('[data-testid="large-results"] .num-value').textContent.replace(/,/g,'')), note:b.querySelector('.block-note').textContent, link:!!b.querySelector('[data-testid="finding-links"]'), vals:[...b.querySelectorAll('.hbar-val')].map(e=>e.textContent)}})()`);
  const topTools = [...toolsApi].sort((a, b) => b.result_chars - a.result_chars).slice(0, 8).map(r => r.agent + ':' + r.name);
  check(
    '工具返回：返回字符最多的 8 个工具，过大的返回次数等于接口合计，说明 Codex 的 exec；发现已改善时不显示链接',
    toolResults.bars.join() === topTools.join() && toolResults.large === toolsApi.reduce((a, r) => a + r.large_results, 0) && toolResults.note.includes('exec') && !toolResults.link && toolResults.vals.every(v => /^[\d.]+[KMB]? 字符$/.test(v)),
    JSON.stringify({ toolResults, topTools }),
  );
  check('缓存图块显示相关发现', await ev(`[...document.querySelectorAll('[data-block="cache"] [data-finding-link]')].map(a=>a.dataset.findingLink).join() === 'cache_rebuild' && !document.querySelector('[data-block="context"] [data-finding-link]')`));

  // The Token activity block sits at the bottom of the cost section: fixed trailing 53-week heatmap, weekly bars, and cumulative curve.
  const actApi = await ev(`(async()=>{const u=performance.getEntriesByType('resource').map(e=>e.name).filter(n=>n.includes('/api/v1/usage/series?')&&n.includes('measure=tokens&group=agent&bucket=day')).pop();return u?fetch(u).then(r=>r.json()):null})()`);
  const act = await ev(`(()=>{const b=document.querySelector('[data-block="activity"]');const v=id=>b.querySelector('[data-testid="'+id+'"] .num-value')?.textContent;const cells=[...b.querySelectorAll('rect[data-day]')];return {isLast:b===document.querySelector('[data-section-blocks="cost"]').lastElementChild, total:v('activity-total'), days:v('activity-days'), avg:v('activity-avg'), cells:cells.length, levels:[...new Set(cells.map(c=>Number(c.dataset.level)))].sort(), scale:b.querySelectorAll('.activity-scale i').length, modes:[...b.querySelectorAll('.seg button')].map(x=>x.textContent), note:b.querySelector('.block-note').textContent}})()`);
  const actDayTotals = actApi.buckets.map((_, i) => actApi.series.reduce((a, s) => a + (s.values[i] || 0), 0));
  const actActive = actDayTotals.filter(v => v > 0).length;
  check(
    'Token 活跃度在用量区底部：53 周热力图（365–371 天、0–5 级色阶），活跃天数等于接口，支持按天/按周/累计切换',
    act.isLast && act.cells >= 365 && act.cells <= 371 && act.days === fmtN(actActive) && act.levels.includes(0) && act.levels.includes(5) && act.scale === 6 && act.modes.join() === '按天,按周,累计' && act.note.includes('不受顶部时间范围限制'),
    JSON.stringify({ act, actActive }),
  );
  // Hover an active cell on the heatmap, then switch to Weekly and Cumulative views.
  const activeCell = await ev(`(()=>{const r=[...document.querySelectorAll('[data-block="activity"] rect[data-level="5"]')].pop();r.scrollIntoView({block:'center'});const b=r.getBoundingClientRect();return {day:r.dataset.day, x:b.left+b.width/2, y:b.top+b.height/2}})()`);
  await mouse('mouseMoved', activeCell.x, activeCell.y);
  const actTip = `(()=>{const t=document.querySelector('[data-block="activity"] .tip');return t && {date:t.querySelector('.tip-date')?.textContent, rows:t.querySelectorAll('.tip-row').length, hint:t.querySelector('.tip-hint')?.textContent}})()`;
  check('Token 活跃度悬停提示：显示日期、用量和跳转提示', await waitFor(`(()=>{const t=${actTip};return !!t && !!t.date && t.rows >= 1 && t.hint === '点击查看当天的会话'})()`), JSON.stringify(await ev(actTip)));
  await mouse('mouseMoved', 5, 5);
  await ev(`document.querySelectorAll('[data-block="activity"] .seg button')[1].click()`);
  const weeklyOk = await waitFor(`document.querySelectorAll('[data-block="activity"] .chart svg g[opacity]').length === 53`);
  await ev(`document.querySelectorAll('[data-block="activity"] .seg button')[2].click()`);
  const cumOk = await waitFor(`document.querySelectorAll('[data-block="activity"] .chart svg path[fill="none"]').length === 1 && document.querySelectorAll('[data-block="activity"] .chart svg path[fill-opacity]').length === 1`);
  await ev(`document.querySelectorAll('[data-block="activity"] .seg button')[0].click()`);
  const backDailyOk = await waitFor(`document.querySelectorAll('[data-block="activity"] rect[data-day]').length >= 365`);
  await mouse('mouseMoved', activeCell.x, activeCell.y);
  const backTipOk = await waitFor(`!!document.querySelector('[data-block="activity"] .tip')`);
  await mouse('mouseMoved', 5, 5);
  check('Token 活跃度切换到按周（53 周柱图）、累计（面积折线图）再切回按天并悬停不报错', weeklyOk && cumOk && backDailyOk && backTipOk);
  await ev('window.scrollTo(0, 0)');

  // Codex requests have a time to first token too: Codex's own band medians, and the sentence from Codex's bands.
  await go('#/?agent=codex');
  await waitFor(`location.hash.includes('agent=codex') && !!document.querySelector('[data-block="context"] [data-testid="bands-ttft"]') && !document.querySelector('.stale') && !document.querySelector('[aria-busy="true"]')`, 8000);
  const codexTtft = await ev(ttftRow);
  const codexCtxApi = await ev(`(async()=>{const u=performance.getEntriesByType('resource').map(e=>e.name).filter(n=>n.includes('/api/v1/stats/context?') && new URL(n).searchParams.get('agent')==='codex').pop();return u?fetch(u).then(r=>r.json()):null})()`);
  const codexBands = codexCtxApi?.bands ?? [];
  const codexTimed = codexBands.filter(b => b.ttft_timed >= 20);
  check(
    '只看 Codex 时上下文的首 Token 一行是 Codex 每一档的中位数，等于接口；那句话比较 Codex 最大和最小的一档',
    codexTtft.cells.length === 5 && codexBands.length === 5 && codexTimed.length === 5 && codexTtft.cells.join() === codexBands.map(b => secZh(b.ttft_p50_ms)).join() &&
      codexTtft.sentence === `输入 400K 以上的请求，首 Token 中位数 ${secZh(codexTimed.at(-1).ttft_p50_ms)}；50K 以下 ${secZh(codexTimed[0].ttft_p50_ms)}。`,
    JSON.stringify({ codexTtft, bands: codexBands }),
  );

  // The cost chart's color of each model, for the model speed block's dots.
  await go('#/?section=cost');
  await waitFor(costSettled, 8000);
  const costColors = await ev(`Object.fromEntries([...document.querySelectorAll('[data-block="spend"] .legend span')].map(s=>[s.textContent.trim(), getComputedStyle(s.querySelector('.dot')).backgroundColor]))`);
  // Hash navigations keep the resource entries, and two blocks now read /usage/spans: start the speed section's list empty.
  await ev('performance.clearResourceTimings()');

  // ---- the speed section ----
  await go('#/?section=speed');
  await waitFor(speedSettled, 8000);
  const turnsApi = await apiOf('/stats/turns');
  const tb = await ev(`(()=>{const b=document.querySelector('[data-block="turns"]');return {samples:b.querySelector('[data-testid="turn-samples"]').textContent, lines:b.querySelectorAll('.chart svg path[fill="none"]').length, legend:[...b.querySelectorAll('[data-testid="pick-legend"] button')].map(x=>x.dataset.key), headers:[...b.querySelectorAll('[data-testid="turns-model-table"] thead th')].map(x=>x.querySelector('.hint')?.textContent ?? x.textContent), rows:[...b.querySelectorAll('[data-testid="turns-model-table"] tbody tr')].map(r=>({model:r.dataset.model, turns:r.querySelector('[data-col="turns"]').textContent, delta:r.querySelector('[data-col="delta"]')?.textContent ?? null})), ticks:[...b.querySelectorAll('.chart svg .axis-text')].map(t=>t.textContent).filter(x=>/秒|分|时/.test(x))}})()`);
  const wantTurnModels = turnsApi.by_model.filter(m => m.current.timed > 0).slice(0, 8);
  check(
    '回合耗时：按模型拆线并带每模型表（含对比一天前列），样本数、折线数和表行与接口一致，纵轴是整的时长',
    tb.samples === `${turnsApi.current.timed.toLocaleString('en-US')} 个回合` && tb.lines === wantTurnModels.length &&
      tb.headers.includes('对比一天前') &&
      tb.rows.length === Math.min(10, turnsApi.by_model.length) &&
      wantTurnModels.every((m, i) => tb.rows[i]?.model === m.model && tb.rows[i]?.turns === m.current.timed.toLocaleString('en-US')) &&
      tb.ticks.length >= 3 && tb.ticks.every(x => /^\d+ (秒|分|时)$/.test(x)),
    JSON.stringify({ tb, models: turnsApi.by_model.map(m => [m.model, m.current.timed]) }),
  );
  const tp = await ev(`(()=>{const b=document.querySelector('[data-block="time-parts"]');return {parts:[...b.querySelectorAll('[data-testid="time-shares"] [data-part]')].map(s=>s.dataset.part+':'+s.querySelector('b').textContent), fills:[...new Set([...b.querySelectorAll('.chart svg g[opacity] path')].map(p=>p.getAttribute('fill')))].sort(), note:b.querySelector('.block-note').textContent}})()`);
  const partShares = tp.parts.map(p => parseInt(p.split(':')[1], 10));
  const partTotal = turnsApi.time.reduce((a, x) => a + x.total_ms, 0);
  check(
    '时间构成：五类固定颜色堆叠（等首 Token 和模型生成同一色相），占比相加 100% 并和接口一致，说明只有先思考的请求能分出等首 Token、并行不重复算、Codex 是估算',
    tp.parts.map(p => p.split(':')[0]).join() === 'wait,model,tool,ask,other' && partShares.reduce((a, x) => a + x, 0) === 100 &&
      turnsApi.time.map(x => x.part).join() === 'wait,model,tool,ask,other' &&
      Math.abs(partShares[0] - (turnsApi.current.wait_ms / partTotal) * 100) <= 1 && Math.abs(partShares[1] - (turnsApi.current.model_ms / partTotal) * 100) <= 1 &&
      partShares[0] > 0 && partShares[0] < partShares[1] && partShares[0] + partShares[1] >= 50 && partShares[2] >= 25 && partShares[3] > 0 &&
      tp.fills.join() === ['var(--miss-append)', 'var(--part-wait)', 'var(--s1)', 'var(--s2)', 'var(--s3)'].sort().join() &&
      turnsApi.current.wait_ms === turnsApi.time[0].total_ms && turnsApi.current.model_ms === turnsApi.time[1].total_ms &&
      tp.note.includes('先思考') && tp.note.includes('只算一次') && tp.note.includes('Codex'),
    JSON.stringify({ tp, partShares }),
  );
  // The per-model turn table above pushes this chart below the first screen.
  const tpBox = await ev(`(()=>{const s=document.querySelector('[data-block="time-parts"] .chart svg');s.scrollIntoView({block:'center'});const r=s.getBoundingClientRect();return [r.left,r.top,r.width,r.height]})()`);
  await mouse('mouseMoved', tpBox[0] + tpBox[2] * 0.62, tpBox[1] + tpBox[3] * 0.5);
  check('时间构成的悬停提示列出各类和合计', await waitFor(`document.querySelectorAll('[data-block="time-parts"] .tip .tip-row').length >= 4 && !!document.querySelector('[data-block="time-parts"] .tip .tip-total')`), await ev(`document.querySelector('[data-block="time-parts"] .tip')?.innerText`));
  await mouse('mouseMoved', 5, 5);
  // Time to first token and generation speed moved from the span table to the model speed block.
  const spanHead = await ev(`[...document.querySelectorAll('[data-testid="span-table"] thead th')].map(x=>x.textContent)`);
  check(
    '各步骤的耗时：表里不再有首 Token P50 和生成速度两列，也没有那段说明；其余列和表下的耗时说明还在',
    spanHead.join() === 'Span,次数,P50,P90,P99,最大,总耗时,失败' && (await ev(`document.querySelector('[data-testid="span-table"] tfoot tr').cells.length`)) === 8 &&
      !(await ev(`!!document.querySelector('[data-testid="span-timing-note"],[data-testid="span-coverage"],[data-testid="span-table"] [data-col]')`)) &&
      (await ev(`[...document.querySelectorAll('[data-block="latency"] .foot-note')].map(p=>p.textContent).join('|')`)).startsWith('模型请求的耗时从发出请求算到响应结束'),
    JSON.stringify(spanHead),
  );
  // The model speed block: the page's own two requests, by type for the totals and by name for the rows.
  const spansOf = by => ev(`(async()=>{const u=performance.getEntriesByType('resource').map(e=>e.name).filter(n=>n.includes('/api/v1/usage/spans?') && new URL(n).searchParams.get('by')==='${by}').pop();return u?fetch(u).then(r=>r.json()):null})()`);
  const speedTypeApi = await spansOf('type');
  const speedNameApi = await spansOf('name');
  const speedRead = `(()=>{const b=document.querySelector('[data-block="model-speed"]');const v=id=>b.querySelector('[data-testid="'+id+'"]');const num=id=>v(id)?.querySelector('.num-value');const cov=[v('speed-gen')?.querySelector('.num-sub'),v('speed-ttft')?.querySelector('.num-sub')];return {title:b.querySelector('h2').textContent, gen:num('speed-gen')?.textContent, genTitle:num('speed-gen')?.title, ttft:num('speed-ttft')?.textContent, ttftTitle:num('speed-ttft')?.title, cov:cov[0]?.textContent, covTtft:cov[1]?.textContent, covSize:cov.map(e=>e?parseFloat(getComputedStyle(e).fontSize):0), covTop:cov.map(e=>e?e.getBoundingClientRect().top:0), head:[...b.querySelectorAll('thead th')].map(x=>x.textContent), rows:[...b.querySelectorAll('[data-testid="speed-table"] tbody tr')].map(r=>({model:r.dataset.model, name:r.cells[0].textContent, gen:r.querySelector('[data-col="gen"] .speed-val').textContent, bar:parseFloat(r.querySelector('[data-col="gen"] .hbar-track i')?.style.width ?? 'NaN'), ttft:r.querySelector('[data-col="ttft"]').textContent, samples:r.querySelector('[data-col="samples"]').textContent, dot:getComputedStyle(r.querySelector('.dot')).backgroundColor, muted:[...r.cells].slice(1).map(c=>c.classList.contains('muted')), titles:[...r.cells].slice(1).map(c=>c.title)})), untimed:v('speed-untimed')?.textContent ?? null, empty:b.querySelector('[data-testid="empty"]')?.textContent ?? null, error:!!b.querySelector('.error-block'), note:b.querySelector('.block-note').textContent}})()`;
  const spd = await ev(speedRead);
  const tpsZh = v => (v == null ? '–' : `${fmtN(v)} Token/秒`);
  const speedLlm = speedTypeApi?.spans.find(r => r.key === 'llm');
  check(
    '模型速度：在时间构成之后、各步骤的耗时之前；生成速度和首 Token P50 等于接口按类型的模型请求一行；两个数后面各写有这个数的请求数，同在一行',
    !!speedLlm && spd.title === '模型速度' && speedLlm.gen_timed >= 20 && speedLlm.ttft_timed >= 20 &&
      spd.gen === tpsZh(speedLlm.gen_tps) && spd.ttft === secZh(speedLlm.ttft_p50_ms) && !spd.genTitle && !spd.ttftTitle &&
      spd.cov === `${fmtN(speedLlm.gen_timed)} / ${fmtN(speedLlm.count)} 个请求` && spd.covTtft === `${fmtN(speedLlm.ttft_timed)} / ${fmtN(speedLlm.count)} 个请求` &&
      spd.covSize[1] === spd.covSize[0] && Math.abs(spd.covTop[1] - spd.covTop[0]) < 2,
    JSON.stringify({ spd: { gen: spd.gen, ttft: spd.ttft, cov: spd.cov, covTtft: spd.covTtft, covSize: spd.covSize, covTop: spd.covTop, titles: [spd.genTitle, spd.ttftTitle] }, speedLlm }),
  );
  // One row per model with a generation speed or a time to first token, most requests with a speed first, ties by name.
  const speedModels = (speedNameApi?.spans ?? []).filter(r => r.type === 'llm');
  const speedRowsOf = models => models.filter(r => r.gen_timed > 0 || r.ttft_timed > 0).sort((a, b) => b.gen_timed - a.gen_timed || a.name.localeCompare(b.name));
  const wantRows = speedRowsOf(speedModels);
  const fastest = Math.max(...wantRows.map(r => r.gen_tps ?? 0));
  const rowMatches = (r, w) =>
    r.model === w.name && r.name === w.name && r.gen === tpsZh(w.gen_tps) && r.ttft === (w.ttft_timed > 0 ? secZh(w.ttft_p50_ms) : '–') && r.samples === `${fmtN(w.gen_timed)} / ${fmtN(w.count)}`;
  const rowsOk =
    spd.head.join() === '模型,生成速度,首 Token P50,样本' && wantRows.length >= 6 && spd.rows.length === wantRows.length &&
    wantRows.every((w, i) => rowMatches(spd.rows[i], w) && Math.abs(spd.rows[i].bar - (w.gen_tps / fastest) * 100) < 0.5);
  const claudeRows = spd.rows.filter(r => /^claude-/.test(r.model));
  const gptRows = spd.rows.filter(r => /^gpt-/.test(r.model));
  check(
    '模型速度：每个有生成速度或首 Token 时间的模型一行，按有生成速度的请求数降序；Claude Code 和 Codex 的模型都有生成速度和首 Token 时间；条按最快的一行缩放，数值、首 Token P50 和样本（有生成速度的请求数）都等于接口按名称的行',
    rowsOk && spd.rows.some(r => r.bar === 100) && claudeRows.length >= 3 && gptRows.length >= 2 && claudeRows.length + gptRows.length === spd.rows.length &&
      claudeRows.every(r => r.ttft !== '–' && parseInt(r.gen, 10) >= 60 && parseInt(r.gen, 10) <= 200) && gptRows.every(r => r.ttft !== '–' && parseInt(r.gen, 10) >= 50 && parseInt(r.gen, 10) <= 75),
    JSON.stringify({ rows: spd.rows.map(({ dot, titles, ...r }) => r), wantRows }),
  );
  // The time to first token's hover: its own sample count, or why none is available.
  const ttftCellOf = w =>
    w.ttft_timed === 0
      ? { muted: true, title: '这组请求暂无首 Token 记录。Codex 的回合级读数见回合详情。' }
      : w.ttft_timed < 20
        ? { muted: true, title: `只有 ${fmtN(w.ttft_timed)} 个请求有首 Token 时间，不到 20 个，样本太少，仅供参考` }
        : { muted: false, title: `${fmtN(w.ttft_timed)} 个请求有首 Token 时间` };
  const ttftCellOk = (r, w) => r.muted[1] === ttftCellOf(w).muted && r.titles[1] === ttftCellOf(w).title;
  check(
    '模型速度：默认范围里样本都够，生成速度和样本不灰、没有提示；首 Token 一格悬停写出有首 Token 时间的请求数',
    rowsOk && wantRows.every(w => w.gen_timed >= 20) &&
      wantRows.every((w, i) => {
        const r = spd.rows[i];
        return !r.muted[0] && !r.muted[2] && !r.titles[0] && !r.titles[2] && ttftCellOk(r, w);
      }),
    JSON.stringify(spd.rows.map(r => [r.model, r.muted, r.titles])),
  );
  const shared = spd.rows.filter(r => r.model in costColors);
  check(
    '模型速度：模型的圆点和费用图里同一个模型的颜色相同，互不相同',
    shared.length >= 6 && shared.length === spd.rows.length && shared.every(r => r.dot === costColors[r.model]) && new Set(spd.rows.map(r => r.dot)).size === spd.rows.length,
    JSON.stringify({ costColors, dots: spd.rows.map(r => [r.model, r.dot]) }),
  );
  check(
    '模型速度：默认范围里每个有请求的模型都有生成速度或首 Token 时间，表下没有那一行',
    speedModels.every(r => r.gen_timed > 0 || r.ttft_timed > 0) && spd.untimed === null,
    JSON.stringify({ untimed: spd.untimed }),
  );
  check(
    '模型速度：说明扣除首 Token、各 Agent 的计时来源和样本门槛，并区分回合与请求的首 Token 时间',
    spd.note.includes('（输出 Token 数 − 1）除以首 Token 后的耗时') && spd.note.includes('Claude Code 从先思考的请求推算首 Token') &&
      spd.note.includes('不少于 200 Token') && spd.note.includes('不少于 50 Token 的正文片段') &&
      spd.note.includes('Codex 从无思考或带思考摘要的请求推算首 Token，生成速度采不少于 50 Token 的正文片段和无思考请求输出，回合级首 Token 时间见回合详情') &&
      spd.note.includes('Antigravity、Kimi Code 和 OpenCode 使用原生流式耗时') && spd.note.includes('中位数') && spd.note.includes('不到 20 个'),
    spd.note,
  );
  // A project whose scope holds a model with only a few requests with a generation speed: that speed and its sample are muted, with the reason on hover.
  const speedUrl = await ev(`performance.getEntriesByType('resource').map(e=>e.name).filter(n=>n.includes('/api/v1/usage/spans?') && new URL(n).searchParams.get('by')==='name').pop()`);
  let fewProject = null;
  for (let p = 1; p <= 11 && !fewProject; p++) {
    const u = new URL(speedUrl);
    u.searchParams.set('project_id', String(p));
    const rows = speedRowsOf((await fetch(u).then(r => r.json())).spans.filter(r => r.type === 'llm'));
    if (rows.some(r => r.gen_timed < 20) && rows.some(r => r.gen_timed >= 20)) fewProject = { p, rows };
  }
  if (fewProject) {
    await go(`#/?section=speed&project=${fewProject.p}`);
    await waitFor(`${speedSettled} && location.hash.includes('project=${fewProject.p}')`, 8000);
    await waitFor(`[...document.querySelectorAll('[data-testid="speed-table"] tbody tr')].length === ${fewProject.rows.length}`);
  }
  const fewRows = fewProject ? (await ev(speedRead)).rows : [];
  const fewOf = m => fewProject.rows.find(r => r.name === m);
  check(
    '模型速度：有生成速度的请求不到 20 个的模型，生成速度和样本是灰的，悬停说明样本太少；首 Token 一格按自己的样本；其余的行照常',
    !!fewProject && fewRows.length === fewProject.rows.length && fewRows.some(r => fewOf(r.model).gen_timed < 20) && fewRows.some(r => fewOf(r.model).gen_timed >= 20) &&
      fewRows.every((r, i) => {
        const w = fewProject.rows[i];
        const few = w.gen_timed < 20;
        const why = few ? '有生成速度的请求不到 20 个，样本太少，仅供参考' : '';
        return rowMatches(r, w) && r.muted[0] === few && r.muted[2] === few && r.titles[0] === why && r.titles[2] === why && ttftCellOk(r, w);
      }),
    JSON.stringify({ project: fewProject?.p, fewRows: fewRows.map(({ dot, ...r }) => r) }),
  );
  // Yesterday in one project: some small models have requests but neither number, so the line under the table names them.
  // A past day, because the mock's data for the current hour and day grows while the run goes.
  const yesterday = await ev(dayKey(-1));
  await go(`#/?section=speed&range=custom&from=${yesterday}&to=${yesterday}`);
  await waitFor(`${speedSettled} && location.hash.includes('from=${yesterday}')`, 8000);
  const dayUrl = await ev(`performance.getEntriesByType('resource').map(e=>e.name).filter(n=>n.includes('/api/v1/usage/spans?') && new URL(n).searchParams.get('by')==='name').pop()`);
  let neitherScope = null;
  for (let p = 1; p <= 11 && !neitherScope; p++) {
    const u = new URL(dayUrl);
    u.searchParams.set('project_id', String(p));
    const models = (await fetch(u).then(r => r.json())).spans.filter(r => r.type === 'llm');
    const neither = models.filter(r => r.count > 0 && r.gen_timed === 0 && r.ttft_timed === 0).sort((a, b) => b.count - a.count || a.name.localeCompare(b.name));
    if (neither.length && speedRowsOf(models).length) neitherScope = { p, neither, rows: speedRowsOf(models) };
  }
  if (neitherScope) {
    await go(`#/?section=speed&range=custom&from=${yesterday}&to=${yesterday}&project=${neitherScope.p}`);
    await waitFor(`${speedSettled} && location.hash.includes('project=${neitherScope.p}')`, 8000);
    await waitFor(`!!document.querySelector('[data-block="model-speed"] [data-testid="speed-untimed"]')`);
  }
  const ns = neitherScope ? await ev(speedRead) : null;
  check(
    '模型速度：有请求、既没有生成速度也没有首 Token 时间的模型只列在表下那一行（正好是这些），并说明两个 agent 各自什么时候才有',
    !!ns && ns.untimed === `${neitherScope.neither.map(r => r.name).join('、')} 没有生成速度和首 Token 时间：Claude Code 只有先思考的响应才有；Codex 只有不少于 50 Token 的回复或无思考输出才有生成速度，无思考或带思考摘要的请求才有首 Token 时间，旧版本记录里没有。` &&
      ns.rows.length === neitherScope.rows.length && neitherScope.rows.every((w, i) => rowMatches(ns.rows[i], w)) && !ns.rows.some(r => neitherScope.neither.some(x => x.name === r.model)),
    JSON.stringify({ scope: neitherScope?.p, untimed: ns?.untimed, rows: ns?.rows.map(r => r.model), neither: neitherScope?.neither.map(r => r.name) }),
  );
  // The same scope narrowed to one of those models: no row at all, so the block says so, with the line under it.
  const lone = neitherScope?.neither[0]?.name;
  if (lone) await go(`#/?section=speed&range=custom&from=${yesterday}&to=${yesterday}&project=${neitherScope.p}&model=${encodeURIComponent(lone)}`);
  const emptyReady =
    !!lone &&
    (await waitFor(`location.hash.includes('model=') && !!document.querySelector('[data-block="model-speed"] [data-testid="empty"]') && !document.querySelector('[data-block="model-speed"] [aria-busy="true"]') && !document.querySelector('.stale')`, 8000));
  const es = emptyReady ? await ev(speedRead) : null;
  check(
    '模型速度：所选范围的模型请求都没有生成速度和首 Token 时间时，显示空状态和表下那一行，没有数字、没有表、没有报错',
    !!es && es.empty === '这段时间的模型请求都没有生成速度和首 Token 时间。' && !es.error && es.rows.length === 0 && es.gen == null && es.cov == null &&
      es.untimed === `${lone} 没有生成速度和首 Token 时间：Claude Code 只有先思考的响应才有；Codex 只有不少于 50 Token 的回复或无思考输出才有生成速度，无思考或带思考摘要的请求才有首 Token 时间，旧版本记录里没有。`,
    JSON.stringify({ lone, es: es && { empty: es.empty, error: es.error, rows: es.rows.length, gen: es.gen, untimed: es.untimed } }),
  );
  // Codex alone: a generation speed and a time to first token for every model.
  await go('#/?section=speed&agent=codex');
  const codexSpeedReady = `location.hash.includes('agent=codex') && !!document.querySelector('[data-testid="speed-table"] tbody tr') && !document.querySelector('[data-block="model-speed"] [aria-busy="true"]') && !!document.querySelector('[data-testid="span-table"] tbody tr') && !document.querySelector('.stale')`;
  const codexReady = await waitFor(codexSpeedReady, 8000);
  const cs = await ev(speedRead);
  const codexLlm = (await spansOf('type'))?.spans.find(r => r.key === 'llm');
  const codexRows = speedRowsOf((await spansOf('name'))?.spans.filter(r => r.type === 'llm') ?? []);
  check(
    '模型速度：只看 Codex 时每个模型都有生成速度和首 Token 时间，首 Token P50 后面是实际有首 Token 时间的请求数，没有表下那一行、没有报错',
    codexReady && !cs.error && cs.empty === null && cs.untimed === null && !!codexLlm && codexLlm.ttft_timed >= 20 &&
      cs.gen === tpsZh(codexLlm.gen_tps) && parseInt(cs.gen, 10) >= 50 && parseInt(cs.gen, 10) <= 75 && cs.ttft === secZh(codexLlm.ttft_p50_ms) && !cs.ttftTitle &&
      cs.cov === `${fmtN(codexLlm.gen_timed)} / ${fmtN(codexLlm.count)} 个请求` && cs.covTtft === `${fmtN(codexLlm.ttft_timed)} / ${fmtN(codexLlm.count)} 个请求` &&
      codexRows.length >= 2 && cs.rows.length === codexRows.length && codexRows.every((w, i) => rowMatches(cs.rows[i], w) && ttftCellOk(cs.rows[i], w)) && cs.rows.every(r => /^gpt-/.test(r.model) && r.ttft !== '–'),
    JSON.stringify({ cs: { gen: cs.gen, ttft: cs.ttft, ttftTitle: cs.ttftTitle, cov: cs.cov, covTtft: cs.covTtft, empty: cs.empty, error: cs.error, untimed: cs.untimed, rows: cs.rows.map(({ dot, ...r }) => r) }, codexLlm, codexRows }),
  );

  // ---- the quality section ----
  await go('#/?section=quality');
  await waitFor(qualitySettled, 8000);
  const errApi = await apiOf('/stats/errors');
  const qs = await ev(`(()=>{const head=document.querySelector('.tile[data-section="quality"]');const i=document.querySelector('[data-block="interrupts"]');const e=document.querySelector('[data-block="errors"]');return {head:head.querySelector('.tile-value').textContent, sub:head.querySelector('.tile-sub').firstChild.textContent, rate:i.querySelector('[data-testid="interrupt-rate"] .num-value').textContent, delta:i.querySelector('[data-testid="interrupt-rate"] .num-delta')?.textContent||'', counts:i.querySelector('[data-testid="interrupt-counts"]').textContent, ticks:[...i.querySelectorAll('.chart svg .axis-text')].map(t=>t.textContent).filter(x=>x.endsWith('%')).map(parseFloat), ilinks:i.querySelectorAll('[data-finding-link]').length, api:e.querySelector('[data-testid="api-error-rate"] .num-value').textContent, tool:e.querySelector('[data-testid="tool-failure-rate"] .num-value').textContent, groups:[...e.querySelectorAll('[data-testid="error-groups"] li')].map(l=>({key:l.dataset.key, n:Number(l.querySelector('.err-count').textContent.replace(/,/g,'')), share:parseFloat(l.querySelector('.err-share').textContent), button:!!l.querySelector('button'), dot:getComputedStyle(l.querySelector('.dot')).backgroundColor})), elinks:e.querySelectorAll('[data-finding-link]').length}})()`);
  check(
    '被打断的回合：中断率和分区头一致，带百分点的对比和计数；纵轴按数据范围取，至少 10 个点',
    qs.rate === qs.head && /个百分点|持平/.test(qs.delta) && /^被打断 [\d,]+ \/ [\d,]+ 个回合$/.test(qs.counts) && qs.ticks[0] > 0 && qs.ticks.at(-1) - qs.ticks[0] >= 10 && qs.ticks.at(-1) <= 100 && qs.ilinks === 0,
    JSON.stringify(qs),
  );
  const trayTotal = await ev(`(async()=>{const u=new URL(performance.getEntriesByType('resource').map(e=>e.name).filter(n=>n.includes('/api/v1/stats/errors?')).pop());u.pathname=u.pathname.replace('/stats/errors','/errors');return (await fetch(u).then(r=>r.json())).total})()`);
  const groupSum = qs.groups.reduce((a, g) => a + g.n, 0);
  check(
    '错误：两个比例，工具失败率和分区头一致；分组之和等于托盘的错误总数，占比约 100%，“其他”不能点，颜色互不相同；限流的发现已改善，不显示链接',
    /^\d+\.\d%$/.test(qs.api) && qs.sub === '被打断的回合 · 工具失败 ' + qs.tool && groupSum === trayTotal && groupSum === errApi.series.reduce((a, x) => a + x.total, 0) && qs.groups.length === errApi.series.length &&
      Math.abs(qs.groups.reduce((a, g) => a + g.share, 0) - 100) <= 3 && qs.groups.filter(g => g.key === 'other').every(g => !g.button) && qs.groups.filter(g => g.key !== 'other').every(g => g.button) &&
      new Set(qs.groups.map(g => g.dot)).size === qs.groups.length && qs.groups.some(g => g.key === 'llm:rate_limit') && qs.elinks === 0,
    JSON.stringify({ qs, trayTotal }),
  );
  // Drill-down: a group, its latest failures, one in full, its session.
  const firstToolGroup = qs.groups.find(g => g.key.startsWith('tool:'));
  await ev(`document.querySelector('[data-testid="error-groups"] li[data-key="${firstToolGroup.key}"] button').click()`);
  const panelOpen = await waitFor(`document.querySelectorAll('[data-testid="error-panel"] .pop-err').length > 0`);
  const panel = await ev(`(()=>{const p=document.querySelector('[data-testid="error-panel"]');const items=[...p.querySelectorAll('.pop-err')];const first=items.find(i=>i.querySelector('.pop-err-text'));return {key:p.dataset.key, title:p.querySelector('h3').textContent, n:items.length, total:Number(p.querySelector('.err-panel-head .muted').textContent.replace(/,/g,'')), head:first?.querySelector('.pop-err-what')?.textContent, link:!!first?.querySelector('a[data-error-session]'), where:first?.querySelector('.pop-err-where')?.textContent, clamped:!!first?.querySelector('.pop-err-text.clamp')}})()`);
  check(
    '点一组错误：下面列出最近的失败，日期时间、工具、会话和项目、三行摘录',
    panelOpen && panel.key === firstToolGroup.key && panel.total === firstToolGroup.n && panel.n === Math.min(20, firstToolGroup.n) && panel.title.endsWith('调用失败') &&
      /^\d+月\d+日 \d\d:\d\d · /.test(panel.head || '') && panel.link && panel.where.includes(' · ') && panel.clamped,
    JSON.stringify(panel),
  );
  await ev(`[...document.querySelectorAll('[data-testid="error-panel"] .pop-err')].find(i=>i.querySelector('.pop-err-text')).querySelector('.pop-err-head').click()`);
  check('点一条错误显示全文，工具调用还显示输入', await waitFor(`document.querySelectorAll('[data-testid="error-panel"] [data-testid="error-detail"] pre').length === 2 && document.querySelector('[data-testid="error-panel"] [data-testid="error-detail"]').textContent.includes('输入')`));
  const errLink = await ev(`(()=>{const a=document.querySelector('[data-testid="error-panel"] a[data-error-session]');a.scrollIntoView({block:'center'});const r=a.getBoundingClientRect();return {id:a.dataset.errorSession,x:r.left+r.width/2,y:r.top+r.height/2,title:a.textContent,untitled:a.classList.contains('untitled')}})()`);
  await click(errLink.x, errLink.y);
  const errSession = await waitFor(`!!document.querySelector('[data-testid="session-page"] .stat-strip') && location.hash.includes('session=')`);
  const errSessionTitle = await ev(`document.querySelector('[data-testid="session-page"] h1')?.textContent || ''`);
  await key('Escape');
  const errBack = await waitFor(`!document.querySelector('[data-testid="session-page"]') && document.activeElement?.dataset?.errorSession === ${JSON.stringify(errLink.id)} && !!document.querySelector('[data-testid="error-panel"]')`);
  check('错误里的会话标题打开那个会话的会话页，返回后焦点回到链接，列表还开着', errSession && errBack && (errLink.untitled || errSessionTitle === errLink.title), JSON.stringify({ errLink, errSessionTitle, errSession, errBack }));
  await ev(`document.querySelector('[data-testid="error-panel-close"]').click()`);
  check('收起错误列表', await waitFor(`!document.querySelector('[data-testid="error-panel"]') && !document.querySelector('[data-testid="error-groups"] button[aria-expanded="true"]')`));

  const healthRows = `[...document.querySelectorAll('[data-testid="tool-health"] tbody tr')]`;
  const health = await ev(`(()=>{const rows=${healthRows};return {n:rows.length, f:rows.map(r=>Number(r.children[3].textContent.replace(/,/g,''))), all:document.querySelector('[data-testid="tools-all"]')?.textContent||'', links:[...document.querySelectorAll('[data-block="tool-health"] [data-finding-link]')].map(a=>a.dataset.findingLink)}})()`);
  const healthApi = await apiOf('/stats/tools');
  check(
    '工具健康：按失败数排的前 15 个，“显示全部 N 个”，相关发现是失败循环',
    health.n === 15 && health.f.every((v, i) => i === 0 || health.f[i - 1] >= v) && health.all === `显示全部 ${healthApi.length} 个` && health.links.join() === 'tool_failure_loop',
    JSON.stringify(health),
  );
  await ev(`document.querySelector('[data-testid="tools-all"]').click()`);
  check('点“显示全部”列出全部工具', await waitFor(`${healthRows}.length === ${healthApi.length}`));

  const tz = await ev('Intl.DateTimeFormat().resolvedOptions().timeZone');
  const findingsApi = await (await fetch(base + '/api/v1/findings?tz=' + encodeURIComponent(tz))).json();
  const findingOf = id => findingsApi.findings.find(f => f.id === id);
  const share = v => (v == null ? '–' : (v > 0 && v < 1 ? v.toFixed(1) : String(Math.round(v))) + '%');
  const habitNums = `(()=>{const n=id=>{const e=document.querySelector('[data-testid="'+id+'"]');return e&&{v:e.querySelector('.num-value').textContent, sub:e.querySelector('.num-sub')?.textContent||''}};return {unverified:n('habit-unverified'), unanchored:n('habit-unanchored'), pressure:n('pressure-compacted'), long:n('pressure-long'), charts:[document.querySelectorAll('[data-block="habits"] .chart svg').length, document.querySelectorAll('[data-block="pressure"] .chart svg').length], lines:document.querySelectorAll('[data-block="habits"] .chart svg path[fill="none"]').length, flags:document.querySelectorAll('[data-testid="habits-filter"]').length, links:[...document.querySelectorAll('[data-block="habits"] [data-finding-link], [data-block="pressure"] [data-finding-link]')].map(a=>a.dataset.findingLink)}})()`;
  const fu = findingOf('unverified_edits'), fo = findingOf('opener_without_anchor'), fp = findingOf('context_pressure');
  const habitsMatch = h =>
    h.unverified.v === share(fu.metric.values.at(-1)) && h.unverified.sub === `${fu.params.count} / ${fu.params.total}` &&
    h.unanchored.v === share(fo.metric.values.at(-1)) && h.unanchored.sub === `${fo.params.count} / ${fo.params.total}` && h.pressure.v === String(fp.params.count);
  const h30 = await ev(habitNums);
  check(
    '验证和开场、上下文压力（30 天）：按 7 天窗口的两条线，最新一个窗口等于发现页的数，相关发现各一条，不筛选时没有筛选说明',
    habitsMatch(h30) && h30.charts.join() === '1,1' && h30.lines === 2 && h30.flags === 0 && h30.links.join() === 'unverified_edits,context_pressure',
    JSON.stringify({ h30, fu: fu.params, fo: fo.params, fp: fp.params }),
  );
  const hbBox = await ev(`(()=>{const s=document.querySelector('[data-block="habits"] .chart svg');s.scrollIntoView({block:'center'});const r=s.getBoundingClientRect();return [r.left,r.top,r.width,r.height]})()`);
  await mouse('mouseMoved', hbBox[0] + hbBox[2] * 0.9, hbBox[1] + hbBox[3] * 0.5);
  check('验证和开场的悬停提示写窗口和分母', await waitFor(`(()=>{const t=document.querySelector('[data-block="habits"] .tip');return !!t && t.querySelector('.tip-date').textContent.includes('至') && t.textContent.includes('个改码会话') && t.textContent.includes('条开场')})()`), await ev(`document.querySelector('[data-block="habits"] .tip')?.innerText`));
  await mouse('mouseMoved', 5, 5);

  await go('#/?section=quality&range=7');
  await waitFor(`${qualitySettled} && location.hash.includes('range=7')`, 8000);
  await ev(`document.querySelector('[data-testid="tools-all"]')?.click()`);
  await sleep(100);
  const loops7 = await ev(`${healthRows}.reduce((a,r)=>a+Number(r.children[4].textContent.replace(/,/g,'')),0)`);
  const h7 = await ev(habitNums);
  check('7 天：工具健康的重复失败合计等于发现页失败循环的失败次数', loops7 === findingOf('tool_failure_loop').params.failures && loops7 > 0, `${loops7} vs ${findingOf('tool_failure_loop').params.failures}`);
  check('7 天只有一个窗口：两块各给两个数，不画图，数和发现页相同', habitsMatch(h7) && h7.charts.join() === '0,0' && /^\d+$/.test(h7.long.v), JSON.stringify(h7));

  await go('#/?section=quality&model=claude-opus-5-5');
  await waitFor(`${qualitySettled} && location.hash.includes('model=')`, 8000);
  const habitsUrl = await ev(`performance.getEntriesByType('resource').map(e=>e.name).filter(n=>n.includes('/api/v1/stats/habits?')).pop()`);
  check('设置了模型筛选时两块都说明只跟随 Agent 和项目筛选，请求里不带模型', (await ev(`[...document.querySelectorAll('[data-testid="habits-filter"]')].filter(e=>e.textContent.includes('只跟随 Agent 和项目筛选')).length`)) === 2 && !habitsUrl.includes('model='), habitsUrl);

  // Hours hold fewer than 20 turns: the rate has gaps, and the block still draws or says why it cannot.
  await go('#/?section=quality&range=24h');
  await waitFor(`location.hash.includes('range=24h') && !!document.querySelector('[data-testid="interrupt-rate"]') && !document.querySelector('.stale') && !document.querySelector('[aria-busy="true"]')`, 8000);
  const hourTurns = await apiOf('/stats/turns');
  check('24 小时：回合不到 20 个的小时不给中断率，图块照样画出或说明原因', hourTurns.interrupt_rate.some(v => v == null) && hourTurns.p90.some(v => v == null) && (await ev(`!!document.querySelector('[data-block="interrupts"] .chart svg') || document.querySelector('[data-block="interrupts"] [data-testid="empty"]')?.textContent.includes('不到 20 个')`)), JSON.stringify(hourTurns.interrupt_rate));

  await go('#/?section=quality&agent=codex');
  await waitFor(`${qualitySettled} && location.hash.includes('agent=codex')`, 8000);
  const codexApi = await ev(`(()=>{const n=document.querySelector('[data-testid="api-error-rate"]');return {v:n.querySelector('.num-value').textContent, title:n.querySelector('.num-value').title, delta:!!n.querySelector('.num-delta'), note:document.querySelector('[data-block="errors"] .block-note').textContent, groups:[...document.querySelectorAll('[data-testid="error-groups"] li')].map(l=>l.dataset.key)}})()`);
  check('只看 Codex 时 API 错误率是“–”，悬停和说明写 Codex 不记录 API 错误，分组只有工具', codexApi.v === '–' && codexApi.title.includes('Codex') && !codexApi.delta && codexApi.note.includes('Codex 的本地记录没有 API 错误') && codexApi.groups.every(k => k.startsWith('tool:') || k === 'other'), JSON.stringify(codexApi));

  // ---- links between blocks and findings, both ways ----
  await go('#/?section=quality');
  await waitFor(qualitySettled, 8000);
  await ev(`document.querySelector('[data-block="tool-health"] [data-finding-link="tool_failure_loop"]').click()`);
  const inView = sel => `(()=>{const e=document.querySelector(${JSON.stringify(sel)});if(!e)return false;const r=e.getBoundingClientRect();return r.top>=0&&r.top<innerHeight*0.5})()`;
  const toCard = await waitFor(`location.hash.startsWith('#/findings') && location.hash.includes('finding=tool_failure_loop') && !!document.querySelector('article[data-finding="tool_failure_loop"]')`);
  await sleep(600);
  const cardShown = await ev(inView('article[data-finding="tool_failure_loop"]'));
  check('图块里的相关发现打开发现页并滚到那张卡片', toCard && cardShown, `${await ev('location.hash')} ${await ev(`document.querySelector('article[data-finding="tool_failure_loop"]')?.getBoundingClientRect().top`)}`);
  await ev(`document.querySelector('article[data-finding="tool_failure_loop"] [data-trend]').click()`);
  const toBlock = await waitFor(`location.hash.includes('section=quality') && location.hash.includes('block=tool-health') && !location.hash.includes('finding=') && ${qualitySettled}`, 8000);
  await sleep(800);
  const blockShown = await ev(inView('[data-block="tool-health"]'));
  check('发现卡片的“查看趋势”打开统计页的那个分区并滚到对应的图块', toBlock && blockShown, `${await ev('location.hash')} top=${await ev(`document.querySelector('[data-block="tool-health"]').getBoundingClientRect().top`)} scrollY=${await ev('scrollY')}`);
  const bar = await ev(`(()=>{const p=document.querySelector('[data-testid="page-bar"]');const b=p.getBoundingClientRect();const f=document.querySelector('[data-testid="filter-project"]').getBoundingClientRect();return {y:scrollY, top:b.top, filters:f.top>=0&&f.bottom<=b.bottom, block:document.querySelector('[data-block="tool-health"]').getBoundingClientRect().top-b.bottom, stuck:p.classList.contains('stuck'), hit:document.elementFromPoint(f.left+f.width/2,f.top+f.height/2)?.dataset.testid}})()`);
  check('统计页往下滚时时间范围和筛选固定在顶部，滚到的图块停在它下面', bar.y > 0 && bar.top === 0 && bar.filters && bar.stuck && bar.hit === 'filter-project' && bar.block >= 0, JSON.stringify(bar));
  await ev(`document.querySelector('.tile[data-section="speed"]').click()`);
  check('换分区后地址里不留图块', await waitFor(`location.hash.includes('section=speed') && !location.hash.includes('block=')`), await ev('location.hash'));
  const trendHrefs = await (async () => {
    await go('#/findings');
    await waitFor(`document.querySelectorAll('article[data-finding] [data-trend]').length === 10`);
    return ev(`Object.fromEntries([...document.querySelectorAll('article[data-finding]')].map(a=>[a.dataset.finding, a.querySelector('[data-trend]').getAttribute('href')]))`);
  })();
  check(
    '每张发现卡片都有“查看趋势”，指向对应的分区和图块',
    trendHrefs.cache_rebuild === '#/?section=cost&block=cache' && trendHrefs.premium_readonly === '#/?section=cost&block=models' && trendHrefs.large_command_output === '#/?section=cost&block=tool-results' &&
      trendHrefs.rate_limited === '#/?section=quality&block=errors' && trendHrefs.opener_without_anchor === '#/?section=quality&block=habits' && trendHrefs.long_sessions === '#/?section=quality&block=pressure',
    JSON.stringify(trendHrefs),
  );
  await ev(`document.querySelector('article[data-finding="cache_rebuild"] [data-trend]').click()`);
  await waitFor(`location.hash.includes('block=cache') && ${costSettled}`, 8000);
  await sleep(800);
  check('从缓存重建的发现回到用量分区的缓存图块', await ev(inView('[data-block="cache"]')), `top=${await ev(`document.querySelector('[data-block="cache"]').getBoundingClientRect().top`)}`);

  // Too few samples: a small model in one project for a week has fewer than 20 finished turns.
  const thin = await ev(`(async()=>{const d=new Date();const to=new Date(d.getFullYear(),d.getMonth(),d.getDate()+1).getTime();const from=new Date(d.getFullYear(),d.getMonth(),d.getDate()-6).getTime();for(const m of ['claude-sonnet-5','gpt-6.1-mini']){for(let p=1;p<=11;p++){const q='from='+from+'&to='+to+'&model='+m+'&project_id='+p;const h=await fetch('/api/v1/stats/heads?'+q).then(r=>r.json());if(h.current.waited_turns>0&&h.current.interrupt_rate===null){const c=await fetch('/api/v1/stats/cache?bucket=day&'+q).then(r=>r.json());return {m,p,turns:h.current.waited_turns,noHit:c.hit_rate.every(v=>v==null)}}}}return null})()`);
  let thinOk = false;
  if (thin) {
    await go(`#/?range=7&model=${thin.m}&project=${thin.p}`);
    thinOk = await waitFor(`(()=>{const v=document.querySelector('.tile[data-section="quality"] .tile-value');return !!v && v.textContent==='–' && v.title.includes('不到 20 个') && ${thin.noHit ? `!!document.querySelector('[data-testid="no-hit-rate"]')` : 'true'}})()`);
  }
  check('样本不够时分区头显示“–”并说明样本太少，命中率画不出时说明原因', !!thin && thin.noHit && thinOk, JSON.stringify(thin));

  // Ranges of hours: finer buckets, labelled by time of day.
  await go('');
  await waitFor(chartReady);
  await ev(`[...document.querySelectorAll('.seg button')].find(b=>b.textContent==='24 小时').click()`);
  const hourly = await waitFor(`location.hash.includes('range=24h') && !document.querySelector('.stale') && /\\d\\d:\\d\\d/.test(document.querySelector('[data-testid="range-sub"]').textContent)`);
  const hourTicks = await ev(`[...document.querySelectorAll('.chart svg .axis-text')].map(e=>e.textContent).filter(x=>/^\\d\\d:00$/.test(x)).length`);
  check('切到 24 小时后按小时分桶', hourly && hourTicks >= 6, `ticks=${hourTicks} sub=${await ev(`document.querySelector('[data-testid="range-sub"]').textContent`)}`);
  const vsText = `document.querySelector('.tile .sr-only').textContent`;
  check('对比说明跟着范围变', (await ev(vsText)).includes('24 小时') || (await ev(vsText)).includes('无法对比'), await ev(vsText));
  await ev(`[...document.querySelectorAll('.seg button')].find(b=>b.textContent==='1 小时').click()`);
  check('切到 1 小时后是 12 个 5 分钟的桶', await waitFor(`location.hash.includes('range=1h') && !document.querySelector('.stale')`) && (await ev(`performance.getEntriesByType('resource').some(e=>e.name.includes('/usage/series') && e.name.includes('bucket=5m'))`)));

  // Custom ranges: popover with calendar, shortcuts, date inputs and hour selectors.
  const setDate = (testId, v) =>
    ev(`(()=>{const el=document.querySelector('[data-testid="${testId}"]');Object.getOwnPropertyDescriptor(HTMLInputElement.prototype,'value').set.call(el,${JSON.stringify(v)});el.dispatchEvent(new Event('input',{bubbles:true}));return true})()`);
  const sub = `document.querySelector('[data-testid="range-sub"]').innerText`;
  // A series request for the local day or hour `key` with bucket `b`.
  const seriesFrom = (key, b) =>
    `performance.getEntriesByType('resource').some(e=>e.name.includes('/usage/series') && e.name.includes('bucket=${b}') && e.name.includes('from='+new Date(${JSON.stringify(key.includes('T') ? key.replace('T', ' ') + ':00' : key)}.replace(/-/g,'/')).getTime()))`;
  await go('#/?range=7');
  await waitFor(chartReady);
  await ev(`document.querySelector('[data-testid="range-custom-trigger"]').click()`);
  const d = { m13: await ev(dayKey(-13)), m6: await ev(dayKey(-6)), m20: await ev(dayKey(-20)), m1: await ev(dayKey(-1)), today: await ev(dayKey(0)) };
  const customStart = await waitFor(`!!document.querySelector('[data-testid="range-popover"]') && location.hash === '#/?range=7' && document.querySelector('[data-testid="range-from"]')?.value === '${d.m6}' && document.querySelector('[data-testid="range-to"]')?.value === '${d.today}' && document.querySelector('[data-testid="range-from-hour"]')?.dataset.value === '0' && document.querySelector('[data-testid="range-to-hour"]')?.dataset.value === '24'`);
  check('点“自定义”打开弹层并从当前范围开始，未应用时不改地址', customStart, await ev('location.hash'));
  await setDate('range-from', d.m13);
  await ev(`document.querySelector('[data-testid="range-apply"]').click()`);
  const want13 = await ev(zhDay(-13));
  const custom14 = await waitFor(`!document.querySelector('[data-testid="range-popover"]') && location.hash.includes('range=custom&from=${d.m13}&to=${d.today}') && ${sub}.startsWith(${JSON.stringify(want13)}) && !document.querySelector('.stale')`);
  check('改开始日期并应用后范围、说明和对比都跟着变', custom14 && (await ev(vsText)).includes('14 天'), `${await ev(sub)} / ${await ev(vsText)}`);
  check('超过两天的自定义范围按天分桶', await waitFor(seriesFrom(d.m13, 'day')));
  // A headless page never has focus, so focus and blur fire only with focus emulated.
  await ev(`document.querySelector('[data-testid="range-custom-trigger"]').click()`);
  await waitFor(`!!document.querySelector('[data-testid="range-popover"]')`);
  await c.send('Emulation.setFocusEmulationEnabled', { enabled: true });
  await ev(`document.querySelector('[data-testid="range-from"]').focus()`);
  await setDate('range-from', '0002-11-01');
  await sleep(150);
  check('无效日期时禁用应用且不改地址', (await ev(`document.querySelector('[data-testid="range-apply"]').disabled`)) && (await ev('location.hash')).includes('from=' + d.m13), await ev('location.hash'));
  await ev(`document.querySelector('[data-testid="range-from"]').blur()`);
  check('离开日期框后显示回有效日期', await waitFor(`document.querySelector('[data-testid="range-from"]').value === '${d.m13}'`));
  await c.send('Emulation.setFocusEmulationEnabled', { enabled: false });
  await setDate('range-to', d.m20);
  await select('range-from-hour', '9');
  await select('range-to-hour', '15');
  const previewOk = await waitFor(`document.querySelector('[data-testid="range-preview"]')?.textContent?.includes('6 小时')`);
  await ev(`document.querySelector('[data-testid="range-apply"]').click()`);
  const want20 = await ev(zhDay(-20));
  const sixHours = await waitFor(`location.hash.includes('from=${d.m20}T09&to=${d.m20}T15') && ${sub}.startsWith(${JSON.stringify(want20 + ' 09:00 至 ' + want20 + ' 15:00')}) && /费用按 API 价格折算|部分费用未计入/.test(${sub})`);
  check('支持小时粒度筛选，6 小时按 15 分钟分桶', previewOk && sixHours && (await waitFor(seriesFrom(d.m20 + 'T09', '15m'))), `${await ev('location.hash')} / ${await ev(sub)}`);
  await c.send('Page.reload');
  check('刷新后自定义小时范围保留', await waitFor(`location.hash.includes('from=${d.m20}T09&to=${d.m20}T15') && document.querySelector('[data-testid="range-custom-trigger"]')?.getAttribute('aria-pressed') === 'true' && document.querySelector('[data-testid="range-custom-trigger"]')?.textContent?.includes('09:00–15:00')`, 6000));
  await ev(`document.querySelector('[data-testid="range-custom-trigger"]').click()`);
  await waitFor(`!!document.querySelector('[data-shortcut="yesterday"]')`);
  await ev(`document.querySelector('[data-shortcut="yesterday"]').click()`);
  const yestOk = await waitFor(`!document.querySelector('[data-testid="range-popover"]') && location.hash.includes('from=${d.m1}&to=${d.m1}') && !document.querySelector('.stale')`);
  check('快捷选项“昨天”一键生效并按小时分桶', yestOk && (await waitFor(seriesFrom(d.m1, 'hour'))), await ev('location.hash'));
  await ev(`[...document.querySelectorAll('.seg button')].find(b=>b.textContent==='30 天').click()`);
  check('换回预设范围后地址里不留日期', await waitFor(`location.hash === '' && document.querySelector('[data-testid="range-custom-trigger"]')?.textContent === '自定义'`), await ev('location.hash'));

  // Filters on every dimension, and narrowing to a row of the table.
  await go('');
  await waitFor(chartReady);
  await waitFor(`Number(document.querySelector('[data-testid="filter-model"]')?.dataset.optionCount) > 3`);
  await select('filter-model', 'claude-opus-5-5');
  const opusOnly = await waitFor(`(()=>{const k=${tableKeys};return location.hash.includes('model=claude-opus-5-5') && k.join()==='claude-opus-5-5' && !document.querySelector('.stale')})()`);
  const modelOpts = await ev(`Number(document.querySelector('[data-testid="filter-model"]')?.dataset.optionCount || 0)`);
  check('按模型筛选：表里只剩这个模型，下拉仍列出其他模型', opusOnly && modelOpts > 3 && (await ev(`document.querySelector('[data-testid="filter-model"]').classList.contains('active')`)), `${JSON.stringify(await ev(tableKeys))} opts=${modelOpts}`);
  await ev(`document.querySelector('[data-testid="clear-filters"]').click()`);
  check('清除筛选', await waitFor(`location.hash === '' && !document.querySelector('[data-testid="clear-filters"]')`), await ev('location.hash'));

  await go('#/?group=project');
  await waitFor(`document.querySelectorAll('[data-testid="usage-table"] tbody tr').length > 5 && !document.querySelector('.stale')`);
  check('“无项目”一行不能点，其他项目行可以', await ev(`(()=>{const r=document.querySelector('[data-testid="usage-table"] tr[data-key="0"]');const a=document.querySelector('[data-testid="usage-table"] tr[data-key="1"]');return !!r && !r.classList.contains('clickable') && a.classList.contains('clickable') && a.title==='只看 api-server，按模型拆开'})()`));
  await ev(`document.querySelector('[data-testid="usage-table"] tr[data-key="1"]').click()`);
  const drilled = await waitFor(`location.hash === '#/?project=1' && document.querySelector('[data-testid="filter-project"]').dataset.value === '1' && ${tableKeys}.every(k=>!/^\\d+$/.test(k)) && !document.querySelector('.stale')`);
  check('点项目行：只看这个项目，按模型拆开', drilled, `${await ev('location.hash')} ${JSON.stringify(await ev(tableKeys))}`);
  const drillModel = await ev(`${tableKeys}[0]`);
  await ev(`document.querySelector('[data-testid="usage-table"] tr[data-key="${drillModel}"]').focus()`);
  await key('Enter');
  check('键盘再细化一层：项目 + 模型，按 Agent 拆开', await waitFor(`location.hash.includes('group=agent') && location.hash.includes('model=') && location.hash.includes('project=1') && !document.querySelector('.stale')`), await ev('location.hash'));
  await ev('history.back()');
  check('后退一层回到只看这个项目', await waitFor(`location.hash === '#/?project=1'`), await ev('location.hash'));
  await ev('history.back()');
  check('浏览器后退逐层退回', await waitFor(`location.hash === '#/?group=project' && document.querySelector('[data-testid="filter-project"]').dataset.value === ''`), await ev('location.hash'));

  await go(`#/sessions?project=1&model=${drillModel}`);
  await waitFor(`document.querySelectorAll('[data-testid="sessions-table"] tbody tr').length > 0`);
  const sessChips = await ev(`[...document.querySelectorAll('.chip')].map(c=>c.textContent.replace('×','').trim())`);
  const sessProjects = await ev(`[...new Set([...document.querySelectorAll('[data-testid="sessions-table"] tbody tr')].map(r=>r.children[1].textContent))]`);
  check('会话页带上模型和项目筛选，标签写项目名', sessChips.includes('项目：api-server') && sessChips.includes('模型：' + drillModel) && sessProjects.join() === 'api-server', JSON.stringify({ sessChips, sessProjects }));

  // The table by day: the chart's numbers, newest day first.
  await go('#/?range=7');
  await waitFor(chartReady);
  await ev(`[...document.querySelectorAll('.table-head .seg button')].find(b=>b.textContent==='按天').click()`);
  const byDay = await waitFor(`location.hash.includes('view=time') && document.querySelectorAll('[data-testid="bucket-table"] tbody tr').length === 7`);
  const firstDay = await ev(`document.querySelector('[data-testid="bucket-table"] tbody tr td').textContent`);
  const money = sel => `Number(${sel}.replace(/[^0-9.]/g,''))`;
  // The heads load on their own; the chart can be drawn while they are still placeholders.
  await waitFor(`/\\d/.test(document.querySelector('.tile[data-section="cost"] .tile-value')?.textContent || '')`);
  const tile = await ev(money(`document.querySelector('.tile[data-section="cost"] .tile-value').textContent`));
  const total = await ev(money(`document.querySelector('[data-testid="bucket-total"]').textContent`));
  check('按天表：7 行、最新的一天在最上面、合计等于费用指标', byDay && firstDay.startsWith(await ev(zhDay(0))) && Math.abs(tile - total) <= Math.max(0.011, tile * 0.001), `${firstDay} tile=${tile} total=${total}`);
  const cols = await ev(`[...document.querySelectorAll('[data-testid="bucket-table"] thead th')].map(t=>t.dataset.key||t.textContent)`);
  const legend = await ev(`[...document.querySelectorAll('[data-block="spend"] .legend span')].map(s=>s.textContent)`);
  check('按天表的列和图例一一对应，合计紧跟日期', cols.length === legend.length + 2 && cols[1] === '合计', JSON.stringify({ cols, legend }));
  const yKey2 = await ev(dayKey(-1));
  await ev(`document.querySelectorAll('[data-testid="bucket-table"] tbody tr')[1].click()`);
  check('点按天表的一行打开那天的会话', await waitFor(`location.hash.startsWith('#/sessions') && location.hash.includes('day=${yKey2}')`), await ev('location.hash'));
  await go('#/?range=24h&view=time');
  check('24 小时范围下切换按钮写“按小时”', await waitFor(`[...document.querySelectorAll('.table-head .seg button')].map(b=>b.textContent).join()==='汇总,按小时' && document.querySelectorAll('[data-testid="bucket-table"] tbody tr').length === 24`));
  await go('#/?section=speed&view=time');
  check('延迟按天表没有合计', await waitFor(`!!document.querySelector('[data-testid="bucket-table"]') && ![...document.querySelectorAll('[data-testid="bucket-table"] th')].some(t=>t.textContent==='合计')`));

  await go('');
  // The section's first load has to be over, or its own requests would count as refetches.
  await waitFor(costSettled, 8000);
  await sleep(300);
  const count = `performance.getEntriesByType('resource').filter(e=>e.name.includes('/api/v1/usage/summary')).length`;
  const statusCount = `performance.getEntriesByType('resource').filter(e=>e.name.includes('/api/v1/status')).length`;
  const before = await ev(count);
  const statusBefore = await ev(statusCount);
  await control('emit=changed');
  const refetched = await waitFor(`${count} > ${before}`, 7000);
  await control('emit=changed');
  await control('emit=changed');
  await sleep(1500);
  const burst = (await ev(count)) - before;
  const statusBurst = (await ev(statusCount)) - statusBefore;
  check('收到 changed 后重新取数，5 秒内最多一次', refetched && burst === 1 && statusBurst === 1, `summary=${burst} status=${statusBurst}`);

  // Skeletons only after 200 ms of waiting, then the real chart.
  await go('#/sessions');
  await waitFor(`document.querySelectorAll('[data-testid="sessions-table"] tbody tr').length > 0`);
  await control('delay=/usage/series&ms=1500');
  const sk = await ev(`(async()=>{const wait=ms=>new Promise(r=>setTimeout(r,ms));document.querySelector('.nav button[data-page="usage"]').click();await wait(100);const early=!!document.querySelector('.chart-skeleton');await wait(350);const late=!!document.querySelector('.chart-skeleton');return [early,late]})()`);
  const skDone = await waitFor(`!document.querySelector('.chart-skeleton') && !!document.querySelector('.chart svg')`, 4000);
  check('慢加载时 200ms 后才出现骨架，数据到了换成图', sk[0] === false && sk[1] === true && skDone, JSON.stringify(sk));

  await control('fail=/usage/series&count=1');
  await go('');
  const errShown = await waitFor(`!!document.querySelector('.error-block')`);
  const others = await ev(`!!document.querySelector('.tile-value') && !document.querySelector('.tile-value.sk') && !!document.querySelector('[data-testid="usage-table"]')`);
  const errText = await ev(`document.querySelector('.error-block')?.innerText || ''`);
  await c.shot(join(OUT, 'check-error.png'));
  await ev(`document.querySelector('.error-block button').click()`);
  const recovered = await waitFor(`!document.querySelector('.error-block') && !!document.querySelector('.chart svg')`);
  check('一个区块读取失败时只影响它，重试后恢复', errShown && others && errText.includes('无法读取趋势图') && recovered, errText);

  await control('reset=1');
  await navigate(base + '/?mock=backfill#/');
  const bf = await waitFor(`!!document.querySelector('[data-testid="backfill"]') && document.querySelector('[data-testid="empty"]')?.textContent.includes('正在首次读取')`);
  check('首次回填：侧栏显示进度，空状态说明正在读取', bf, await ev(`(document.querySelector('[data-testid="backfill"]')?.innerText||'') + ' | ' + (document.querySelector('[data-testid="empty"]')?.textContent||'')`));
  await c.shot(join(OUT, 'check-backfill.png'));

  await navigate(base + '/?mock=recent#/?range=7');
  const recent = await waitFor(`document.querySelectorAll('.tile [data-testid="no-earlier"]').length === 3 && !document.querySelector('.tile-value.sk')`);
  const recentText = await ev(`[...document.querySelectorAll('.tile .sr-only')].map(e=>e.textContent).join(' | ')`);
  await waitFor(`!!document.querySelector('[data-block="cache"] [data-testid="hit-rate"]') && !!document.querySelector('[data-block="context"] [data-testid="context-p50"]')`);
  const blockDeltas = await ev(`document.querySelectorAll('.stat-block .num-delta').length`);
  check('数据刚开始时不显示环比，改为说明；图块里的数字也不带对比', recent && !(await ev(`!!document.querySelector('.tile-delta b')`)) && recentText.includes('更早的数据不全，无法对比') && blockDeltas === 0, `${recentText} / block deltas ${blockDeltas}`);
  await c.shot(join(OUT, 'check-recent.png'));
  await navigate(base + '/?mock=recent#/?range=30');
  await waitFor(`!!document.querySelector('.tile-value') && !document.querySelector('.sk')`);

  await navigate(base + '/?mock=empty#/popover');
  await waitFor(`!!document.querySelector('[data-testid="today-cost"]')`);
  check('未检测到 Claude Code 时托盘面板不显示“Claude Code 额度”', !(await ev(`!!document.querySelector('[data-testid="limits"] .lim-group[data-agent="claude-code"]')`)), await ev(`document.querySelector('[data-testid="limits"]')?.innerText`));

  await navigate(base + '/?mock=no-claude-limits#/popover');
  await waitFor(`!!document.querySelector('[data-testid="limits"]')`);
  check('检测到 Claude Code 但没有额度时托盘面板写“未读到”', await waitFor(`document.querySelector('[data-testid="limits"] .lim-group[data-agent="claude-code"]')?.innerText.replace(/\\s+/g,' ') === 'Claude Code 未读到'`), await ev(`document.querySelector('[data-testid="limits"]')?.innerText`));

  await navigate(base + '/?mock=empty#/');
  check('没有用量时的空状态与回填时不同', await waitFor(`document.querySelector('[data-testid="empty"]')?.textContent === '这段时间没有用量。'`), await ev(`document.querySelector('[data-testid="empty"]')?.textContent`));

  await navigate(base + '/?mock=unauthorized#/');
  check('缺少令牌时显示整页说明', await waitFor(`document.querySelector('[data-testid="unauthorized"]')?.innerText.includes('令牌')`));

  await navigate(base + '/#/status');
  check('状态页：概况、按 Agent、对账表', await waitFor(`document.querySelectorAll('[data-testid="agents-table"] tbody tr').length === 2 && document.querySelectorAll('[data-testid="reconcile-table"] tbody tr').length >= 4`));

  await navigate(base + '/#/sessions');
  await waitFor(`document.querySelectorAll('[data-testid="sessions-table"] tbody tr').length > 0`);
  const untitled = await ev(`(()=>{const els=[...document.querySelectorAll('[data-testid="sessions-table"] .untitled')];return {n:els.length, texts:[...new Set(els.map(e=>e.textContent))], ok:els.every(e=>{const s=getComputedStyle(e);const td=e.closest('td');return s.fontWeight==='400'&&s.color==='rgb(104, 103, 97)'&&s.whiteSpace==='nowrap'&&e.getBoundingClientRect().height<=22})}})()`);
  check('无标题的会话按来源显示弱化文字且不换行', untitled.n > 0 && untitled.ok && untitled.texts.includes('自动化运行') && untitled.texts.includes('无标题'), JSON.stringify(untitled));
  check('内联 SVG 图标，不请求 /favicon.ico', await ev(`document.querySelector('link[rel="icon"]')?.getAttribute('href').startsWith('data:image/svg+xml')`));

  // ---- findings ----
  await control('reset=1');
  await navigate(base + '/#/findings');
  const countOf = `document.querySelector('[data-testid="findings-count"]')?.textContent ?? ''`;
  const groupOf = id => `document.querySelector('article[data-finding="${id}"]')?.closest('section')?.dataset.group`;
  await waitFor(`!!document.querySelector('section[data-group]')`);
  check('导航上显示新发现的条数', (await ev(countOf)) === '5', await ev(countOf));
  const groups = await ev(`[...document.querySelectorAll('section[data-group]')].map(s=>s.dataset.group+':'+s.querySelector('.group-title span').textContent)`);
  check('六个分组按顺序出现并带条数', JSON.stringify(groups) === JSON.stringify(['new:5', 'adopted:1', 'not_improved:1', 'improved:2', 'good:4', 'ignored:1']), JSON.stringify(groups));
  check('每条发现都有依据和建议，确认的影响写金额，估计的写范围', await ev(`(()=>{const a=[...document.querySelectorAll('article[data-finding]')];return a.length===10&&a.every(x=>x.querySelector('h3').textContent&&x.querySelectorAll('dd').length>=2)&&document.querySelector('article[data-finding="cache_rebuild"] [data-testid="impact"]').innerText.includes('$16.20')&&document.querySelector('article[data-finding="premium_readonly"] [data-testid="impact"]').innerText.includes('可省 $11–$28')&&!document.querySelector('article[data-finding="advisor_cost"] [data-testid="impact"]')})()`));
  check('已采纳的发现显示基线和采纳日期', await ev(`/基线 46%，[0-9]+月[0-9]+日 采纳/.test(document.querySelector('article[data-finding="opener_without_anchor"] [data-testid="baseline-line"]')?.textContent||'')`));
  check('没有证据的发现不显示触发点', await ev(`!document.querySelector('article[data-finding="rate_limited"] .evidence') && !!document.querySelector('article[data-finding="rate_limited"]')`));

  const btn = (id, text) => `[...document.querySelectorAll('article[data-finding="${id}"] button')].find(b=>b.textContent===${JSON.stringify(text)})`;
  await ev(`${btn('cache_rebuild', '采纳')}.click()`);
  check('采纳后移到“待复查”，导航条数减 1', await waitFor(`${groupOf('cache_rebuild')}==='adopted' && (${countOf})==='4'`), `${await ev(groupOf('cache_rebuild'))} ${await ev(countOf)}`);

  await ev(`${btn('premium_readonly', '忽略')}.click()`);
  await waitFor(`document.activeElement?.matches('article[data-finding="premium_readonly"] input')`);
  await c.send('Input.insertText', { text: '这周在做调研' });
  await ev(`${btn('premium_readonly', '确认忽略')}.click()`);
  const ignored = await waitFor(`${groupOf('premium_readonly')}==='ignored' && (${countOf})==='3'`);
  check('忽略时可以写原因，之后显示在“已忽略”里', ignored && (await ev(`document.querySelector('article[data-finding="premium_readonly"] .reason')?.textContent`)) === '忽略原因：这周在做调研', await ev(`document.querySelector('article[data-finding="premium_readonly"]')?.innerText`));

  await ev(`${btn('premium_readonly', '恢复')}.click()`);
  check('恢复后回到新发现', await waitFor(`${groupOf('premium_readonly')}==='new' && (${countOf})==='4'`));
  await ev(`${btn('cache_rebuild', '撤销采纳')}.click()`);
  check('撤销采纳后回到新发现', await waitFor(`${groupOf('cache_rebuild')}==='new' && (${countOf})==='5'`));

  await control('fail=/findings/advisor_cost/state&count=1');
  await ev(`${btn('advisor_cost', '采纳')}.click()`);
  const saveErr = await waitFor(`document.querySelector('article[data-finding="advisor_cost"] .save-error')?.textContent.startsWith('没有保存')`);
  check('状态请求失败时在按钮旁说明，发现留在原处', saveErr && (await ev(groupOf('advisor_cost'))) === 'new' && (await ev(countOf)) === '5', await ev(`document.querySelector('article[data-finding="advisor_cost"] .save-error')?.textContent`));

  await ev(`[...document.querySelectorAll('article[data-finding="cache_rebuild"] .link-btn')][0].click()`);
  check('“再显示 N 条”列出其余证据', await waitFor(`document.querySelectorAll('article[data-finding="cache_rebuild"] .evidence-more li').length === 4`));

  const link = await ev(`(()=>{const a=document.querySelector('article[data-finding="cache_rebuild"] a.session-link');const r=a.getBoundingClientRect();return {id:a.dataset.evidenceSession,x:r.left+r.width/2,y:r.top+r.height/2}})()`);
  await click(link.x, link.y);
  const drawerOpen = await waitFor(`!!document.querySelector('[data-testid="session-page"] .stat-strip') && location.hash.includes('session=') && location.hash.startsWith('#/findings')`);
  await key('Escape');
  const backToLink = await waitFor(`!document.querySelector('[data-testid="session-page"]') && document.activeElement?.dataset?.evidenceSession === ${JSON.stringify(link.id)}`);
  check('证据里的会话标题打开会话页，返回后焦点回到链接', drawerOpen && backToLink, `${drawerOpen} ${backToLink}`);

  await c.send('Browser.grantPermissions', { origin: base, permissions: ['clipboardReadWrite', 'clipboardSanitizedWrite'] });
  await ev(`document.querySelector('article[data-finding="unverified_edits"] .snippet button').click()`);
  check('复制片段后按钮显示“已复制”', await waitFor(`document.querySelector('article[data-finding="unverified_edits"] .snippet button').textContent === '已复制'`));

  await viewport(880, 820);
  await viaSettings({ lang: 'en' });
  await go('#/findings');
  await waitFor(`document.querySelector('main h1')?.textContent === 'Findings' && !!document.querySelector('article[data-finding]')`);
  await sleep(200);
  const ovF = await ev(overflow.replace(".side-foot label'", ".side-foot label,.mini div,.aside .k,.aside .v,.group-title'"));
  check('英文在 880 宽时发现页不溢出', ovF.length === 0, JSON.stringify(ovF));
  await viaSettings({ lang: 'zh' });
  await viewport(1320, 820);

  await navigate(base + '/?mock=empty#/findings');
  check('没有发现时的空状态', await waitFor(`document.querySelector('[data-testid="empty"]')?.textContent === '这 7 天没有发现需要留意的问题。'`), await ev(`document.querySelector('[data-testid="empty"]')?.textContent`));
  check('没有新发现时导航不显示条数', !(await ev(`!!document.querySelector('[data-testid="findings-count"]')`)));
  await navigate(base + '/?mock=backfill#/findings');
  check('首次回填时发现页说明正在读取', await waitFor(`document.querySelector('[data-testid="empty"]')?.textContent.includes('正在首次读取')`));
  await control('reset=1');

  // ---- report ----
  await control('reset=1');
  await navigate(base + '/#/report');
  const reportReady = `!!document.querySelector('[data-testid="report"]') && !document.querySelector('.stale')`;
  await waitFor(reportReady);
  const rep = await ev(`({dims:document.querySelectorAll('.dim[data-dimension]').length, hl:document.querySelectorAll('[data-testid="highlights"] li').length, sg:document.querySelectorAll('[data-testid="suggestions"] li').length, auto:document.querySelector('[data-testid="autonomy"]').innerText, outcomes:!!document.querySelector('[data-testid="outcomes"]'), usage:document.querySelector('[data-testid="report-usage"]').textContent, options:Number(document.querySelector('[data-testid="report-period"]')?.dataset.optionCount || 0), warn:!!document.querySelector('.dim[data-dimension="iteration"] .verdict .dot'), crit:document.querySelector('.dim[data-dimension="quality"] .verdict .dot')?.style.background, plain:!document.querySelector('.dim[data-dimension="context"] .verdict .dot')})`);
  check('报告页：三件事、建议、自主性、八个维度、结果分布、分析用量', rep.dims === 8 && rep.hl === 3 && rep.sg === 3 && rep.auto.includes('L4') && rep.outcomes && rep.usage.includes('codex/') && rep.options === 2, JSON.stringify(rep));
  check('结论只在“有明确短板”和“造成返工或浪费”两档带点', rep.warn && rep.crit === 'var(--critical)' && rep.plain, JSON.stringify(rep));
  const strips = await ev(`(()=>{const b=[...document.querySelectorAll('[data-behavior="states_goal"] .mark-btn')];return {n:b.length, kinds:[...new Set(b.map(x=>x.querySelector('.u').className))], cnt:document.querySelector('[data-behavior="states_goal"] .cnt').textContent, prev:document.querySelector('[data-behavior="states_goal"] .prev').textContent}})()`);
  const repSampled = await ev(`fetch('/api/v1/reports/'+encodeURIComponent(document.querySelector('[data-testid="report"]').dataset.report)).then(r=>r.json()).then(r=>r.sampled)`);
  check('圆点阵列：每个精读的会话一个点，旁边是做到数和上期', strips.n === repSampled && strips.n > 0 && strips.cnt.includes('/') && strips.prev.includes('/'), JSON.stringify(strips));

  const dot = await ev(`(()=>{const b=[...document.querySelectorAll('.mark-btn')].find(x=>x.dataset.mark==='done');const r=b.getBoundingClientRect();return {id:b.dataset.markSession,x:r.left+r.width/2,y:r.top+r.height/2}})()`);
  await mouse('mouseMoved', dot.x, dot.y);
  const tip = await waitFor(`!!document.querySelector('.mark-tip .mark-tip-quote')`);
  check('悬停圆点显示会话标题和原话', tip, await ev(`document.querySelector('.mark-tip')?.innerText`));
  await click(dot.x, dot.y);
  const dOpen = await waitFor(`!!document.querySelector('[data-testid="session-page"]') && location.hash.includes('session=')`);
  await key('Escape');
  const dBack = await waitFor(`!document.querySelector('[data-testid="session-page"]') && document.activeElement?.dataset?.markSession === ${JSON.stringify(dot.id)}`);
  check('点圆点打开会话页，返回后焦点回到圆点', dOpen && dBack, `${dOpen} ${dBack}`);
  await ev(`document.querySelector('.mark-btn').focus()`);
  check('键盘聚焦圆点也显示提示', await waitFor(`!!document.querySelector('.mark-tip')`));

  const lastDot = await ev(`(()=>{const b=[...document.querySelectorAll('[data-behavior="states_goal"] .mark-btn')].pop();const r=b.getBoundingClientRect();return [r.left+r.width/2,r.top+r.height/2]})()`);
  await mouse('mouseMoved', lastDot[0], lastDot[1]);
  await waitFor(`!!document.querySelector('.mark-tip')`);
  await sleep(100);
  const tipBox = await ev(`(()=>{const r=document.querySelector('.mark-tip').getBoundingClientRect();return {right:r.right, vw:document.documentElement.clientWidth, sw:document.documentElement.scrollWidth}})()`);
  check('最右边的圆点提示也不出窗口', tipBox.right <= tipBox.vw && tipBox.sw <= tipBox.vw, JSON.stringify(tipBox));
  await mouse('mouseMoved', 5, 5);
  const firstSub = await ev(`document.querySelector('[data-testid="report"] .sub').textContent`);
  check('期间一行说明没读成的会话数', firstSub.includes('其中 1 个没有读成'), firstSub);
  await select('report-period', 'r-prev');
  check('期间选择切换到上一份报告', await waitFor(`location.hash.includes('report=r-prev') && document.querySelector('[data-testid="report"]')?.dataset.report === 'r-prev'`) && (await ev(`document.querySelector('[data-testid="report"] .sub').textContent`)) !== firstSub);
  await select('report-period', '');
  await waitFor(`document.querySelector('[data-testid="report"]')?.dataset.report === 'r-latest'`);

  check('生成按钮旁说明这次会读多少', (await ev(`document.querySelector('[data-testid="gen-note"]').textContent`)).startsWith('将精读'));
  await ev(`document.querySelector('[data-testid="generate"]').click()`);
  const sawProgress = await waitFor(`(document.querySelector('[data-testid="run-progress"]')?.textContent || '').includes('正在精读会话') && document.querySelector('[data-testid="run-progress"]').textContent.includes(' / ')`, 4000);
  const newReport = await waitFor(`(()=>{const id=document.querySelector('[data-testid="report"]')?.dataset.report||'';return !document.querySelector('[data-testid="run-progress"]') && id.startsWith('r-') && id!=='r-latest' && id!=='r-prev' && Number(document.querySelector('[data-testid="report-period"]')?.dataset.optionCount) === 3})()`, 15000);
  check('完整生成一次：显示进度，结束后出现新报告', sawProgress && newReport, `${sawProgress} ${newReport} ${await ev(`document.querySelector('[data-testid="report"]')?.dataset.report`)}`);

  await ev(`document.querySelector('[data-testid="generate"]').click()`);
  await waitFor(`!!document.querySelector('[data-testid="run-progress"] button')`, 4000);
  await ev(`document.querySelector('[data-testid="run-progress"] button').click()`);
  check('生成中可以取消', await waitFor(`document.querySelector('[data-testid="gen-note"]')?.textContent === '已取消这次生成。'`, 4000), await ev(`document.querySelector('.gen')?.innerText`));

  // Loading and error states of the report block.
  await navigate(base + '/#/sessions');
  await waitFor(`document.querySelectorAll('[data-testid="sessions-table"] tbody tr').length > 0`);
  await control('delay=/reports/latest&ms=1500');
  const rsk = await ev(`(async()=>{const wait=ms=>new Promise(r=>setTimeout(r,ms));document.querySelector('.nav button[data-page="report"]').click();await wait(100);const early=!!document.querySelector('.lines-skeleton');await wait(350);const late=!!document.querySelector('.lines-skeleton');return [early,late]})()`);
  check('报告慢加载时 200ms 后才出现骨架，然后是报告', rsk[0] === false && rsk[1] === true && (await waitFor(reportReady, 4000)), JSON.stringify(rsk));
  await control('fail=' + encodeURIComponent('GET /reports/latest') + '&count=1');
  await c.send('Page.reload');
  const repErr = await waitFor(`(document.querySelector('.error-block')?.textContent || '').includes('无法读取报告')`);
  await ev(`document.querySelector('.error-block button').click()`);
  check('报告读取失败时显示错误，重试后出现', repErr && (await waitFor(reportReady)));

  await control('reset=1');
  await navigate(base + '/?insight=fail#/report');
  await waitFor(reportReady);
  await ev(`document.querySelector('[data-testid="generate"]').click()`);
  check('生成失败时说明原因', await waitFor(`(document.querySelector('[data-testid="gen-note"]')?.textContent || '').startsWith('这次生成失败了：claude exited')`, 8000), await ev(`document.querySelector('.gen')?.innerText`));

  await control('reset=1');
  await navigate(base + '/?insight=off#/report');
  const off = await waitFor(`!!document.querySelector('[data-testid="report-empty"]') && document.querySelector('[data-testid="generate"]')?.disabled && (document.querySelector('[data-testid="gen-note"]')?.textContent || '').startsWith('模型分析没有开启')`);
  check('分析未开启且没有报告：说明报告是什么，按钮不可用并指向设置', off && (await ev(`!!document.querySelector('[data-testid="report-empty"] a[href="#/settings"]')`)));
  await shot('check-report-off');
  await navigate(base + '/?insight=none#/report');
  check('分析已开启但还没有报告：可以生成', await waitFor(`(document.querySelector('[data-testid="report-empty"]')?.textContent || '').includes('还没有报告') && document.querySelector('[data-testid="generate"]')?.disabled === false`));
  await navigate(base + '/?insight=nocli#/report');
  check('找不到命令行时按钮不可用并说明', await waitFor(`document.querySelector('[data-testid="generate"]')?.disabled && (document.querySelector('[data-testid="gen-note"]')?.textContent || '').includes('没有找到 claude 或 codex')`));

  // ---- settings ----
  await control('reset=1');
  await navigate(base + '/?insight=off#/settings');
  await c.send('Page.reload');
  await waitFor(`!!document.querySelector('[data-testid="retention"]')`);
  // Sets a field the way React sees typing (native setter, then an input event), independent of focus.
  const typeInto = (sel, text) =>
    ev(`(()=>{const e=document.querySelector(${JSON.stringify(sel)});const set=Object.getOwnPropertyDescriptor(HTMLInputElement.prototype,'value').set;e.focus();set.call(e,${JSON.stringify(text)});e.dispatchEvent(new Event('input',{bubbles:true}));return e.value})()`);
  await typeInto('[data-testid="retention"]', '0');
  // Count the writes themselves: resource timing has no method, and the page may still be reading
  // the settings it just loaded, which would look like a request caused by the click.
  await ev(`(()=>{window.__settingsPuts=0;const f=window.fetch;window.fetch=(u,o)=>{if(String(o?.method||'GET').toUpperCase()==='PUT'&&String(u).includes('/api/v1/settings'))window.__settingsPuts++;return f(u,o)};return true})()`);
  await ev(`document.querySelector('[data-testid="save-general"]').click()`);
  const clientErr = await waitFor(`(document.querySelector('[data-section="general"] .save-error')?.textContent || '').includes('1 到 120')`);
  await sleep(300);
  check('保留月数超出范围时就地说明，不发请求', clientErr && (await ev(`window.__settingsPuts`)) === 0, await ev(`document.querySelector('[data-section="general"] .save-error')?.textContent + ' puts=' + window.__settingsPuts`));
  await typeInto('[data-testid="retention"]', '24');
  await control('fail=' + encodeURIComponent('PUT /settings') + '&count=1');
  await ev(`document.querySelector('[data-testid="save-general"]').click()`);
  check('保存失败时显示原因', await waitFor(`(document.querySelector('[data-section="general"] .save-error')?.textContent || '').startsWith('保存失败：database')`), await ev(`document.querySelector('[data-section="general"]')?.innerText.slice(-200) + ' | v=' + document.querySelector('[data-testid="retention"]')?.value`));
  await ev(`document.querySelector('[data-testid="save-general"]').click()`);
  const savedOk = await waitFor(`!!document.querySelector('[data-section="general"] .save-ok')`);
  await c.send('Page.reload');
  await waitFor(`!!document.querySelector('[data-testid="retention"]')`);
  check('保存后显示“已保存”，刷新后保留', savedOk && (await ev(`document.querySelector('[data-testid="retention"]').value`)) === '24', `${savedOk} v=${await ev(`document.querySelector('[data-testid="retention"]')?.value`)}`);

  const locked = await ev(`({dis:document.querySelector('[data-testid="insight-switch"]').disabled, why:document.querySelector('[data-testid="insight-locked"]')?.textContent||''})`);
  await ev(`document.querySelector('[data-testid="show-preview"]').click()`);
  const previewSubs = `[...document.querySelectorAll('[data-testid="preview"] .sub')].map(e => e.textContent).join(' ')`;
  const pv = await waitFor(`(document.querySelector('[data-testid="preview"] .digest')?.textContent || '').includes('[redacted]') && (${previewSubs}).includes('OpenAI（通过 codex 命令行）') && (${previewSubs}).includes('2 处')`);
  const rows = await ev(`document.querySelectorAll('[data-testid="preview-sessions"] tbody tr').length`);
  const stillLocked = await ev(`document.querySelector('[data-testid="insight-switch"]').disabled`);
  check('预览列出下次报告会读的全部会话，只看不确认开关仍锁着', pv && rows > 1 && stillLocked, `rows=${rows} locked=${stillLocked}`);
  const other = await ev(`document.querySelector('[data-testid="preview-sessions"] tbody tr:not(.selected-row)')?.dataset.session`);
  await ev(`document.querySelector('[data-testid="preview-sessions"] tbody tr:not(.selected-row)').click()`);
  check('点列表里的会话显示它的摘要', await waitFor(`document.querySelector('[data-testid="preview-sessions"] tr.selected-row')?.dataset.session === ${JSON.stringify(other)}`));
  await ev(`document.querySelector('[data-testid="confirm-send"]').click()`);
  const unlocked = await waitFor(`document.querySelector('[data-testid="insight-switch"]').disabled === false && !!document.querySelector('[data-testid="consent-ok"]')`);
  check('允许发给所选命令行的厂商之前开关锁着，允许之后才能打开', locked.dis && locked.why.includes('查看会发送什么') && unlocked, JSON.stringify(locked));
  await ev(`document.querySelector('[data-testid="insight-switch"]').click()`);
  await ev(`document.querySelector('[data-testid="save-insight"]').click()`);
  const insightSaved = await waitFor(`!!document.querySelector('[data-section="insight"] .save-ok')`);
  await navigate(base + '/?insight=off#/report');
  check('打开模型分析后报告页可以生成', insightSaved && (await waitFor(`document.querySelector('[data-testid="generate"]')?.disabled === false`)));
  await navigate(base + '/?insight=off#/settings');
  await waitFor(`!!document.querySelector('[data-testid="insight-scope"]')`);
  check('默认读全部会话，不显示抽样数', (await ev(`document.querySelector('[data-testid="insight-scope"]').dataset.value`)) === 'all' && !(await ev(`!!document.querySelector('[data-testid="insight-sample"]')`)));
  await select('insight-scope', 'sample');
  await waitFor(`!!document.querySelector('[data-testid="insight-sample"]')`);
  await typeInto('[data-testid="insight-sample"]', '40');
  await ev(`document.querySelector('[data-testid="save-insight"]').click()`);
  check('抽样数超出 4 到 30 时说明', await waitFor(`(document.querySelector('[data-section="insight"] .save-error')?.textContent || '').includes('4 到 30')`));

  const slState = `document.querySelector('[data-testid="statusline-state"]')?.textContent || ''`;
  check('Claude Code 额度一节显示快照文件的状态和脚本片段', await waitFor(`(${slState}).includes('读到 2 个额度窗口') && document.querySelector('[data-section="limits"] .snippet pre').textContent.includes('> /tmp/claude-statusline-last.json')`), await ev(slState));
  await typeInto('[data-testid="statusline-path"]', 'relative.json');
  await ev(`document.querySelector('[data-testid="save-limits"]').click()`);
  check('快照路径不是绝对路径时说明', await waitFor(`(document.querySelector('[data-section="limits"] .save-error')?.textContent || '').includes('绝对路径')`));
  await typeInto('[data-testid="statusline-path"]', '~/my sl.json');
  await ev(`document.querySelector('[data-testid="save-limits"]').click()`);
  check('快照路径保存后脚本片段跟着变', await waitFor(`!!document.querySelector('[data-section="limits"] .save-ok') && document.querySelector('[data-section="limits"] .snippet pre').textContent.includes('> ~/"my sl.json"')`), await ev(`document.querySelector('[data-section="limits"]')?.innerText.slice(0, 600)`));
  await fetch(base + '/api/v1/settings', { method: 'PUT', body: JSON.stringify({ claude_statusline_file: '' }) });

  const priceRows = `[...document.querySelectorAll('[data-testid="prices-table"] tbody tr')].map(r=>r.dataset.model)`;
  const scopeBtns = `[...document.querySelectorAll('[data-section="prices"] .seg button')]`;
  await waitFor(`${scopeBtns}.length === 2`);
  const usedView = await ev(`({labels:${scopeBtns}.map(b=>b.textContent+':'+b.getAttribute('aria-pressed')), rows:${priceRows}})`);
  check(
    '价格表默认只列数据里用到的模型（含日期和括号后缀的名字）和覆盖过的',
    usedView.labels[0] === '在你的数据里（8）:true' && usedView.labels[1] === '全部模型（10）:false' && usedView.rows.length === 8 &&
      ['claude-haiku-5-5', 'claude-sonnet-5', 'claude-haiku-4-6'].every(m => usedView.rows.includes(m)) && !usedView.rows.includes('gpt-6') && !usedView.rows.includes('unknown'),
    JSON.stringify(usedView),
  );
  const firstRow = await ev(`(()=>{const r=document.querySelector('[data-testid="prices-table"] tbody tr');return {model:r.dataset.model, unpriced:r.dataset.unpriced, text:r.innerText}})()`);
  check('数据里有但没有价格的模型排在最前，说明没有价格', firstRow.model === 'gpt-6.2-preview' && firstRow.unpriced === 'true' && firstRow.text.includes('没有价格'), JSON.stringify(firstRow));
  await ev(`${scopeBtns}[1].click()`);
  const allRows = await ev(priceRows);
  check('切到“全部模型”列出整张价格表', allRows.length === 11 && allRows.includes('gpt-6') && allRows[0] === 'gpt-6.2-preview', JSON.stringify(allRows));
  await ev(`${scopeBtns}[0].click()`);

  await ev(`[...document.querySelectorAll('tr[data-model="gpt-6.2-preview"] button')].find(b=>b.textContent==='添加价格').click()`);
  for (const [f, v] of [['input', '1'], ['output', '4'], ['cache_read', '0.1'], ['cache_write_5m', '0'], ['cache_write_1h', '0']]) await typeInto(`tr[data-model="gpt-6.2-preview"] input[data-field="${f}"]`, v);
  await ev(`[...document.querySelectorAll('tr[data-model="gpt-6.2-preview"] button')].find(b=>b.textContent==='保存').click()`);
  check('给没有价格的模型添加价格', await waitFor(`(()=>{const r=document.querySelector('tr[data-model="gpt-6.2-preview"]');return r&&!r.dataset.unpriced&&r.children[2].textContent==='4'&&r.innerText.includes('你设的')})()`));

  await ev(`[...document.querySelectorAll('tr[data-model="gpt-6.1-sol"] button')].find(b=>b.textContent==='修改').click()`);
  await typeInto('tr[data-model="gpt-6.1-sol"] input[data-field="input"]', '2.5');
  await ev(`[...document.querySelectorAll('tr[data-model="gpt-6.1-sol"] button')].find(b=>b.textContent==='保存').click()`);
  const overridden = await waitFor(`(()=>{const r=document.querySelector('tr[data-model="gpt-6.1-sol"]');return r&&!r.classList.contains('editing')&&r.children[1].textContent==='2.5'&&r.innerText.includes('你设的')})()`);
  await ev(`[...document.querySelectorAll('tr[data-model="gpt-6.1-sol"] button')].find(b=>b.textContent==='恢复内置').click()`);
  const restored = await waitFor(`(()=>{const r=document.querySelector('tr[data-model="gpt-6.1-sol"]');return r.children[1].textContent==='2'&&r.innerText.includes('内置')})()`);
  check('覆盖一个价格再恢复内置', overridden && restored);
  await typeInto('[data-testid="price-filter"]', 'claude');
  check('筛选作用在当前显示的那一组上', await waitFor(`(()=>{const r=${priceRows};return r.length===5&&r.every(x=>x.startsWith('claude'))})()`), JSON.stringify(await ev(priceRows)));
  await control('fail=/pricing/refresh&count=1');
  await ev(`document.querySelector('[data-testid="price-refresh"]').click()`);
  check('更新内置价格失败时说明', await waitFor(`(document.querySelector('[data-section="prices"] .prices-tools .save-error')?.textContent || '').startsWith('保存失败')`));

  await viewport(880, 820);
  await viaSettings({ lang: 'en' });
  await sleep(200);
  const ovSet = await ev(overflow.replace(".side-foot label'", ".side-foot label,.form-grid label,.settings-section h2'"));
  await navigate(base + '/#/report');
  await waitFor(reportReady);
  await sleep(200);
  const ovRep = await ev(overflow.replace(".side-foot label'", ".side-foot label,.auto .k,.auto .v,.auto .p,.dim .name,.verdict,.metric span,.behave span,.key span'"));
  check('英文在 880 宽时报告页和设置页不溢出', ovSet.length + ovRep.length === 0, JSON.stringify([...ovSet, ...ovRep]));
  await viewport(1320, 820);

  // The server's language wins over an older local choice, and the settings form shows it.
  await fetch(base + '/api/v1/settings', { method: 'PUT', body: JSON.stringify({ language: 'en' }) });
  await ev(`localStorage.setItem('tokendot.prefs', JSON.stringify({ theme: 'light', lang: 'zh' }))`);
  await navigate(base + '/#/settings?range=7');
  await waitFor(`!!document.querySelector('[data-testid="lang"]')`);
  const sectionOrder = await ev(`JSON.stringify([...document.querySelectorAll('[data-section]')].map(s=>s.dataset.section))`);
  check(
    '设置页的顺序：通用、模型分析、Claude Code 额度、Kimi Code 额度、Codex 和 Gemini 的重置提醒、价格表、数据',
    sectionOrder === '["general","insight","limits","kimi-limits","codex-reset","gemini-reset","prices","data"]',
    sectionOrder,
  );
  check('设置页显示服务端保存的语言，而不是本地旧值', await waitFor(`document.querySelector('[data-testid="lang"]').dataset.value === 'en' && document.querySelector('main h1').textContent === 'Settings'`), await ev(`document.querySelector('[data-testid="lang"]').dataset.value`));
  await control('reset=1');

  check('全程没有脚本错误', c.errors.length === 0, c.errors.join(' ; '));

  // ---- screenshots ----
  const pages = [
    ['stats-cost', ''],
    ['stats-speed', '#/?section=speed'],
    ['stats-quality', '#/?section=quality'],
    ['sessions', '#/sessions'],
    ['session', '#/sessions'],
    ['trace', '#/sessions'],
    ['findings', '#/findings'],
    ['report', '#/report'],
    ['settings', '#/settings'],
    ['status', '#/status'],
  ];
  for (const theme of ['light', 'dark']) {
    for (const lang of ['zh', 'en']) {
      await viewport(1320, 820);
      await setPrefs(theme, lang);
      for (const [name, hash] of pages) {
        await viewport(1320, 820);
        await go(hash);
        await waitFor(`!!document.querySelector('main h1') && !document.querySelector('[aria-busy="true"]') && !document.querySelector('.sk')`, 6000);
        // A statistics section is long: the window grows to show all its blocks.
        const settled = { 'stats-cost': costSettled, 'stats-speed': speedSettled, 'stats-quality': qualitySettled }[name];
        if (settled) {
          await waitFor(settled, 8000);
          await sleep(300);
          await viewport(1320, await ev('document.documentElement.scrollHeight'));
          await waitFor(settled, 4000);
        }
        if (name === 'session') {
          await ev(`document.querySelector('tr[data-session-id]').click()`);
          await waitFor(`!!document.querySelector('.turn-msg')`);
        }
        // A Claude Code request with a time to first token, so the shot shows it.
        if (name === 'trace') {
          await go(`#/sessions?session=${encodeURIComponent(withTtft.session)}&turn=${encodeURIComponent(withTtft.turn)}&span=${encodeURIComponent(withTtft.span)}`);
          await waitFor(`!!document.querySelector('[data-testid="span-detail"] .span-io') && !!document.querySelector('[data-testid="span-ttft"]')`);
        }
        await sleep(250);
        await c.shot(join(OUT, `${name}-${theme}-${lang}.png`));
      }
      await viewport(380, 640);
      await go('#/popover');
      await waitFor(`!!document.querySelector('[data-testid="limits"]')`);
      await sleep(200);
      await c.shot(join(OUT, `popover-${theme}-${lang}.png`));
    }
  }
} catch (e) {
  check('e2e ran to the end', false, e.stack);
} finally {
  await c?.stop();
  preview?.stop();
}

const failed = results.filter(r => !r.ok).length;
console.log(`\n${results.length - failed} passed, ${failed} failed`);
console.log(`screenshots: ${OUT}`);
process.exit(failed ? 1 : 0);
