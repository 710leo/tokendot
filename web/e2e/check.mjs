// End-to-end check of the built frontend against the mock API.
// Port of e2e/mock-check.mjs (which drove the static mockup) plus checks for
// what the mockup did not have. Run with `pnpm e2e`, which builds first.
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
  const select = (testId, value) => ev(`(()=>{const s=document.querySelector('[data-testid="${testId}"]');s.value=${JSON.stringify(value)};s.dispatchEvent(new Event('change',{bubbles:true}));return true})()`);
  const shot = name => c.shot(join(OUT, name + '.png'));
  const chartReady = `!!document.querySelector('.chart svg') && !document.querySelector('.stale')`;
  const tableKeys = `[...document.querySelectorAll('[data-testid="usage-table"] tbody tr')].map(r=>r.dataset.key)`;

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

  await ev(`document.querySelector('.tile[data-measure="tokens"]').click()`);
  await waitFor(`location.hash.includes('measure=tokens')`);
  check('点 Token 指标后地址和选中态更新', (await ev(`location.hash`)).includes('measure=tokens') && (await ev(`document.querySelector('.tile[data-measure="tokens"]').getAttribute('aria-pressed')`)) === 'true');
  check('Token 指标下出现类型选择', await ev(`!!document.querySelector('[data-testid="token-type"]')`));
  await select('token-type', 'output');
  check('选“输出”后表头变化', await waitFor(`document.querySelector('thead')?.innerText.includes('Token（输出）')`), await ev(`document.querySelector('thead')?.innerText`));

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
  check('切换深色', await waitFor(`getComputedStyle(document.body).backgroundColor === 'rgb(26, 26, 25)'`), await ev(`getComputedStyle(document.body).backgroundColor`));
  await viaSettings({ theme: 'auto' });
  await colorScheme('dark');
  const autoDark = await waitFor(`getComputedStyle(document.body).backgroundColor === 'rgb(26, 26, 25)'`);
  await colorScheme('light');
  const autoLight = await waitFor(`getComputedStyle(document.body).backgroundColor === 'rgb(252, 252, 251)'`);
  check('外观跟随系统', autoDark && autoLight);

  await go('#/popover');
  const popOk = await waitFor(`!!document.querySelector('[data-testid="limits"]')`);
  const pop = await ev(`(()=>{const p=document.querySelector('[data-testid="popover"]');return {w:p.getBoundingClientRect().width, nav:!!document.querySelector('.side'), items:document.querySelectorAll('.pop-item').length, limits:document.querySelector('[data-testid="limits"]').innerText}})()`);
  check('托盘面板路由：340 宽、无导航、额度行', popOk && pop.w === 340 && !pop.nav && pop.limits.includes('Codex 周额度') && pop.limits.includes('Claude Code 5 小时额度') && pop.limits.includes('Claude Code 周额度'), JSON.stringify(pop));
  check('浏览器里没有壳时不显示菜单行', pop.items === 0, JSON.stringify(pop));
  // The mock's earlier days may hold nothing before this time of day (just after midnight), and then the line is rightly absent.
  const todayApi = await (await fetch(base + '/api/v1/today?tz=' + encodeURIComponent(await ev('Intl.DateTimeFormat().resolvedOptions().timeZone')))).json();
  check('托盘面板的 7 天同一时刻对比：有基线就显示', (await ev(`!!document.querySelector('[data-testid="baseline"]')`)) === (todayApi.baseline_cost_usd != null), `baseline=${todayApi.baseline_cost_usd}`);
  const models = await ev(`[...document.querySelectorAll('.pop-model')].map(r=>({key:r.dataset.key,text:r.innerText.replace(/\\s+/g,' '),dot:getComputedStyle(r.querySelector('.dot')).backgroundColor}))`);
  const otherDot = await ev(`getComputedStyle(document.documentElement).getPropertyValue('--s-other').trim()`);
  const last = models[models.length - 1];
  check(
    '托盘模型列表：去掉 $0.00，最多 5 个，其余并入灰色“其他”，每行有 Token 数',
    models.length === 6 && last.key === 'other' && last.text.startsWith('其他') && models.every(m => !m.text.includes('$0.00') && m.key !== 'unknown' && /\d(\.\d)?[KMB]? \$/.test(m.text)) && last.dot === 'rgb(179, 177, 168)' && otherDot === '#b3b1a8',
    JSON.stringify(models),
  );
  // Errors drill-down: count -> groups -> one group's failures -> one failure in full.
  const num = sel => `Number((${sel})?.textContent.replace(/[^0-9]/g, '') || NaN)`;
  const errRow = await ev(`({tag: document.querySelector('[data-testid="errors-row"]')?.tagName, n: ${num(`document.querySelector('[data-testid="errors-row"] .r')`)}})`);
  await ev(`document.querySelector('[data-testid="errors-row"]').click()`);
  const groupsOk = await waitFor(`!!document.querySelector('.pop-group')`);
  const grp = await ev(`({total: ${num(`document.querySelector('.pop-back .r')`)}, sum: [...document.querySelectorAll('.pop-group .r')].reduce((a, e) => a + Number(e.textContent.replace(/[^0-9]/g, '')), 0), title: document.querySelector('.pop-back').textContent, types: [...document.querySelectorAll('[data-testid^="error-groups-"]')].map(e => e.dataset.testid)})`);
  check('点错误数进入分类，分类合计等于点的那个数', errRow.tag === 'BUTTON' && groupsOk && grp.title.includes('今天的错误') && grp.total === errRow.n && grp.sum === errRow.n && grp.types.join() === 'error-groups-llm,error-groups-tool', JSON.stringify({ errRow, grp }));
  const firstGroup = `document.querySelector('[data-testid="error-groups-tool"] .pop-group')`;
  const groupCount = await ev(num(`${firstGroup}.querySelector('.r')`));
  await ev(`${firstGroup}.click()`);
  const spansOk = await waitFor(`document.querySelectorAll('[data-testid="error-spans"] .pop-err').length > 0`);
  const sp = await ev(`(() => { const items = [...document.querySelectorAll('[data-testid="error-spans"] .pop-err')]; const first = items.find(i => i.querySelector('.pop-err-text')); return {n: items.length, total: ${num(`document.querySelector('.pop-back .r')`)}, head: first?.querySelector('.pop-err-what')?.textContent, where: first?.querySelector('.pop-err-where')?.textContent, clamped: !!first?.querySelector('.pop-err-text.clamp'), text: first?.querySelector('.pop-err-text')?.textContent.length}; })()`);
  check('点分类列出具体错误：时间、会话、三行摘录', spansOk && sp.total === groupCount && sp.n === Math.min(groupCount, 50) && /^\d\d:\d\d · /.test(sp.head || '') && !!sp.where && sp.clamped && sp.text > 0, JSON.stringify(sp));
  await ev(`[...document.querySelectorAll('[data-testid="error-spans"] .pop-err')].find(i => i.querySelector('.pop-err-text')).querySelector('.pop-err-head').click()`);
  const detailOk = await waitFor(`document.querySelectorAll('[data-testid="error-detail"] pre').length === 2 && document.querySelector('[data-testid="error-detail"]').textContent.includes('输入')`);
  check('展开一条错误显示完整内容，工具还显示输入', detailOk, await ev(`document.querySelector('[data-testid="error-detail"]')?.innerText.slice(0, 200)`));
  const overflowX = await ev(`[document.documentElement.scrollWidth, document.querySelector('[data-testid="popover"]').scrollWidth, ...[...document.querySelectorAll('.pop-err-text')].map(e => e.scrollWidth - e.clientWidth)]`);
  check('错误列表在 340 宽里不横向溢出', overflowX[0] <= (await ev('window.innerWidth')) && overflowX[1] <= 340 && overflowX.slice(2).every(x => x <= 0), JSON.stringify(overflowX));
  await ev(`document.querySelector('[data-testid="errors-back"]').click()`);
  const backToGroups = await waitFor(`!!document.querySelector('.pop-group')`);
  await ev(`window.dispatchEvent(new Event('blur'))`);
  check('返回到分类；面板失焦后回到今天', backToGroups && (await waitFor(`!!document.querySelector('[data-testid="errors-row"]') && !document.querySelector('.pop-back')`)));

  const { identifier } = await c.send('Page.addScriptToEvaluateOnNewDocument', {
    source: `window.__calls=[];window.__TOKENDOT_SHELL__={open(){__calls.push('open')},settings(){__calls.push('settings')},quit(){__calls.push('quit')}};`,
  });
  // A hash-only navigation keeps the document; reload so the injected script runs.
  await c.send('Page.reload');
  await waitFor(`document.querySelectorAll('.pop-item').length === 3`);
  await ev(`[...document.querySelectorAll('.pop-item')].forEach(b=>b.click())`);
  check('托盘菜单行调用壳的方法', JSON.stringify(await ev('window.__calls')) === '["open","settings","quit"]', JSON.stringify(await ev('window.__calls')));
  await c.send('Page.removeScriptToEvaluateOnNewDocument', { identifier });

  // ---- new checks ----
  await viaSettings({ lang: 'en' });
  await go('');
  await waitFor(chartReady);
  const enOk = await waitFor(`document.querySelector('main h1')?.textContent === 'Usage' && document.documentElement.lang === 'en'`);
  check('语言切换到英文', enOk && (await ev(`document.querySelector('.tile-label').textContent`)) === 'Cost', await ev(`document.querySelector('main h1')?.textContent`));

  await viewport(880, 820);
  await sleep(300);
  const overflow = `(()=>{const bad=[];for(const el of document.querySelectorAll('.tile-label,.tile-value,.tile-delta,.seg button,.btn,.nav button,.chip,.field,th,.legend span,.side-foot label')){if(el.scrollWidth>el.clientWidth+1)bad.push((el.className||el.tagName)+': '+el.textContent.trim().slice(0,40))}if(document.documentElement.scrollWidth>innerWidth+1)bad.push('page scrolls sideways');return bad})()`;
  const ov1 = await ev(overflow);
  await go('#/sessions?day=' + (await ev(dayKey(-1))) + '&agent=claude-code');
  await waitFor(`!!document.querySelector('[data-testid="sessions-table"]')`);
  const ov2 = await ev(overflow);
  await go('#/status');
  await waitFor(`!!document.querySelector('[data-testid="reconcile-table"]')`);
  const ov3 = await ev(overflow);
  check('英文在 880 宽时按钮、表头、指标不溢出', ov1.length + ov2.length + ov3.length === 0, JSON.stringify([...ov1, ...ov2, ...ov3]));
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
  check('默认选中第一个 span 并显示内容', await waitFor(`document.querySelector('.trace-row[aria-selected="true"]') === document.querySelector('.trace-row') && !!document.querySelector('[data-testid="span-detail"] .span-io')`));
  await ev(`document.querySelector('.trace-list').focus()`);
  await key('ArrowDown');
  const second = await ev(`document.querySelectorAll('.trace-row')[1].dataset.spanId`);
  check('方向键移动选中的 span，地址跟着变', await waitFor(`location.hash.includes('span='+encodeURIComponent(${JSON.stringify(second)}).replace(/%3A/g,'%3A')) && document.querySelectorAll('.trace-row')[1].getAttribute('aria-selected') === 'true'`), await ev('location.hash'));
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

  await go('');
  await waitFor(chartReady);
  const note = await ev(`document.querySelector('[data-testid="scope-note"]')?.textContent || ''`);
  check('页头下说明 advisor 与未逐次记录的占比、无价格请求数', /含 advisor 调用 \$[\d,.]+（\d+%）、未逐次记录的用量 \$[\d,.]+（\d+%）/.test(note) && /另有 [\d,]+ 次请求/.test(note), note);
  check('Codex 不提供的值显示“–”并说明', (await ev(`[...document.querySelectorAll('[data-testid="usage-table"] tbody tr')].some(r=>r.lastElementChild.textContent==='–')`)) && (await ev(`!!document.querySelector('.foot-note')`)));

  const colorBefore = await ev(`getComputedStyle(document.querySelector('tr[data-key="gpt-6.1-sol"] .dot')).backgroundColor`);
  await select('filter-agent', 'codex');
  await waitFor(`(()=>{const k=${tableKeys};return k.length>0&&k.every(x=>x.startsWith('gpt-'))&&!document.querySelector('.stale')})()`);
  const colorAfter = await ev(`getComputedStyle(document.querySelector('tr[data-key="gpt-6.1-sol"] .dot')).backgroundColor`);
  await ev(`document.querySelector('.tile[data-measure="errors"]').click()`);
  await waitFor(`location.hash.includes('measure=errors') && !document.querySelector('.stale')`);
  const colorSorted = await ev(`getComputedStyle(document.querySelector('tr[data-key="gpt-6.1-sol"] .dot')).backgroundColor`);
  check('筛选和排序不改变分组颜色', colorBefore === colorAfter && colorAfter === colorSorted, `${colorBefore} / ${colorAfter} / ${colorSorted}`);
  await select('filter-agent', '');

  const dotOf = k => `(()=>{const d=document.querySelector('tr[data-key="${k}"] .dot');return d?getComputedStyle(d).backgroundColor:null})()`;
  await waitFor(`!document.querySelector('.stale') && !!document.querySelector('tr[data-key="claude-opus-5-5"]')`);
  const opusBefore = await ev(dotOf('claude-opus-5-5'));
  await select('group', 'project');
  const folded = await waitFor(`[...document.querySelectorAll('.legend span')].some(s=>s.textContent==='其他') && document.querySelectorAll('[data-testid="usage-table"] tbody tr').length > 8`);
  check('按项目分组超过 8 个时出现“其他”', folded, await ev(`document.querySelector('.legend')?.innerText`));
  await select('group', 'origin');
  await waitFor(`!document.querySelector('.stale') && !!document.querySelector('tr[data-key="human"]')`);
  await select('group', 'model');
  await waitFor(`!document.querySelector('.stale') && !!document.querySelector('tr[data-key="claude-opus-5-5"]')`);
  await sleep(200);
  const opusAfter = await ev(dotOf('claude-opus-5-5'));
  const legendDots = await ev(`[...document.querySelectorAll('.legend .dot')].map(d=>getComputedStyle(d).backgroundColor)`);
  check('切换分组再切回后颜色不变、图例无重复色', opusBefore && opusBefore === opusAfter && new Set(legendDots).size === legendDots.length, `${opusBefore} / ${opusAfter} / ${legendDots}`);

  // Latency: spans by type and by name, with the turns below them.
  await go('#/?measure=latency');
  check('延迟用折线', await waitFor(`document.querySelectorAll('.chart svg path[fill="none"]').length >= 2`));
  const spanKeys = `[...document.querySelectorAll('[data-testid="span-table"] tbody tr')].map(r=>r.dataset.key)`;
  await waitFor(`!!document.querySelector('[data-testid="span-table"] tbody tr')`);
  const byType = await ev(spanKeys);
  check('延迟表按 span 类型列出，底部是回合', byType.includes('llm') && byType.includes('tool:exec') && (await ev(`!!document.querySelector('[data-testid="span-table"] tfoot tr[data-key="turn"]')`)) && !(await ev(`!!document.querySelector('[data-testid="usage-table"]')`)), String(byType));
  const tileP50 = await ev(`document.querySelector('.tile[data-measure="latency"] .tile-value').textContent`);
  const rowP50 = await ev(`document.querySelector('[data-testid="span-table"] tr[data-key="llm"]').children[2].textContent`);
  check('延迟指标的数值是模型请求的 P50', /秒|毫秒/.test(tileP50) && /秒|毫秒/.test(rowP50), `${tileP50} / ${rowP50}`);
  await select('span-by', 'name');
  check('按名称时列出具体的模型和工具', (await waitFor(`${spanKeys}.includes('llm:claude-opus-5-5') && ${spanKeys}.includes('tool:Bash')`)) && (await ev(`location.hash.includes('by=name')`)), String(await ev(spanKeys)));
  await select('span-stat', 'p99');
  check('切换分位数后图的标题跟着变', await waitFor(`document.querySelector('.chart-title').textContent.includes('P99') && !document.querySelector('.stale')`), await ev(`document.querySelector('.chart-title').textContent`));
  check('旧的回合耗时链接打开延迟视图', (await go('#/?measure=turn_p50'), await waitFor(`document.querySelector('.tile[data-measure="latency"]')?.getAttribute('aria-pressed') === 'true'`)));

  // Ranges of hours: finer buckets, labelled by time of day.
  await go('');
  await waitFor(chartReady);
  await ev(`[...document.querySelectorAll('.seg button')].find(b=>b.textContent==='24 小时').click()`);
  const hourly = await waitFor(`location.hash.includes('range=24h') && !document.querySelector('.stale') && /\\d\\d:\\d\\d/.test(document.querySelector('[data-testid="range-sub"]').textContent)`);
  const hourTicks = await ev(`[...document.querySelectorAll('.chart svg .axis-text')].map(e=>e.textContent).filter(x=>/^\\d\\d:00$/.test(x)).length`);
  check('切到 24 小时后按小时分桶', hourly && hourTicks >= 6, `ticks=${hourTicks} sub=${await ev(`document.querySelector('[data-testid="range-sub"]').textContent`)}`);
  check('对比说明跟着范围变', (await ev(`document.querySelector('.tile-delta').textContent`)).includes('24 小时') || (await ev(`document.querySelector('.tile-delta').textContent`)).includes('无法对比'), await ev(`document.querySelector('.tile-delta').textContent`));
  await ev(`[...document.querySelectorAll('.seg button')].find(b=>b.textContent==='1 小时').click()`);
  check('切到 1 小时后是 12 个 5 分钟的桶', await waitFor(`location.hash.includes('range=1h') && !document.querySelector('.stale')`) && (await ev(`performance.getEntriesByType('resource').some(e=>e.name.includes('/usage/series') && e.name.includes('bucket=5m'))`)));

  await go('');
  await waitFor(chartReady);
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
  const recent = await waitFor(`document.querySelectorAll('[data-testid="no-earlier"]').length === 4`);
  const recentText = await ev(`[...document.querySelectorAll('.tile-delta')].map(e=>e.textContent).join(' | ')`);
  check('数据刚开始时不显示环比，改为说明', recent && !(await ev(`!!document.querySelector('.tile-delta b')`)) && recentText.includes('更早的数据不全，无法对比'), recentText);
  await c.shot(join(OUT, 'check-recent.png'));
  await navigate(base + '/?mock=recent#/popover');
  await waitFor(`!!document.querySelector('[data-testid="limits"]')`);
  await sleep(300);
  check('数据不足 7 天时托盘面板不显示对比行', !(await ev(`!!document.querySelector('[data-testid="baseline"]')`)));
  await navigate(base + '/?mock=recent#/?range=30');
  await waitFor(`!!document.querySelector('.tile-value') && !document.querySelector('.sk')`);

  await navigate(base + '/?mock=empty#/popover');
  await waitFor(`!!document.querySelector('[data-testid="limits"]')`);
  check('没有错误时“错误数”是普通的一行，不能点', (await ev(`document.querySelector('[data-testid="errors-row"]')?.tagName`)) === 'DIV');
  check('没有 Claude Code 额度时托盘面板写“未读到”', await waitFor(`document.querySelector('[data-testid="limits"]').innerText.includes('Claude Code 额度') && document.querySelector('[data-testid="limits"]').innerText.includes('未读到')`), await ev(`document.querySelector('[data-testid="limits"]')?.innerText`));

  await navigate(base + '/?mock=empty#/');
  check('没有用量时的空状态与回填时不同', await waitFor(`document.querySelector('[data-testid="empty"]')?.textContent === '这段时间没有用量。'`), await ev(`document.querySelector('[data-testid="empty"]')?.textContent`));

  await navigate(base + '/?mock=unauthorized#/');
  check('缺少令牌时显示整页说明', await waitFor(`document.querySelector('[data-testid="unauthorized"]')?.innerText.includes('令牌')`));

  await navigate(base + '/#/status');
  check('状态页：概况、按 Agent、对账表', await waitFor(`document.querySelectorAll('[data-testid="agents-table"] tbody tr').length === 2 && document.querySelectorAll('[data-testid="reconcile-table"] tbody tr').length >= 4`));

  await navigate(base + '/#/sessions');
  await waitFor(`document.querySelectorAll('[data-testid="sessions-table"] tbody tr').length > 0`);
  const untitled = await ev(`(()=>{const els=[...document.querySelectorAll('[data-testid="sessions-table"] .untitled')];return {n:els.length, texts:[...new Set(els.map(e=>e.textContent))], ok:els.every(e=>{const s=getComputedStyle(e);const td=e.closest('td');return s.fontWeight==='400'&&s.color==='rgb(137, 135, 129)'&&s.whiteSpace==='nowrap'&&e.getBoundingClientRect().height<=22})}})()`);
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
  const rep = await ev(`({dims:document.querySelectorAll('.dim[data-dimension]').length, hl:document.querySelectorAll('[data-testid="highlights"] li').length, sg:document.querySelectorAll('[data-testid="suggestions"] li').length, auto:document.querySelector('[data-testid="autonomy"]').innerText, outcomes:!!document.querySelector('[data-testid="outcomes"]'), usage:document.querySelector('[data-testid="report-usage"]').textContent, options:document.querySelectorAll('[data-testid="report-period"] option').length, warn:!!document.querySelector('.dim[data-dimension="iteration"] .verdict .dot'), crit:document.querySelector('.dim[data-dimension="quality"] .verdict .dot')?.style.background, plain:!document.querySelector('.dim[data-dimension="context"] .verdict .dot')})`);
  check('报告页：三件事、建议、自主性、八个维度、结果分布、分析用量', rep.dims === 8 && rep.hl === 3 && rep.sg === 3 && rep.auto.includes('L4') && rep.outcomes && rep.usage.includes('claude 2.1.311') && rep.options === 2, JSON.stringify(rep));
  check('结论只在“有明确短板”和“造成返工或浪费”两档带点', rep.warn && rep.crit === 'var(--critical)' && rep.plain, JSON.stringify(rep));
  const strips = await ev(`(()=>{const b=[...document.querySelectorAll('[data-behavior="states_goal"] .mark-btn')];return {n:b.length, kinds:[...new Set(b.map(x=>x.querySelector('.u').className))], cnt:document.querySelector('[data-behavior="states_goal"] .cnt').textContent, prev:document.querySelector('[data-behavior="states_goal"] .prev').textContent}})()`);
  check('圆点阵列：每个抽样会话一个点，旁边是做到数和上期', strips.n === 12 && strips.cnt.includes('/') && strips.prev.includes('/'), JSON.stringify(strips));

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

  check('生成按钮旁说明这次会读多少', (await ev(`document.querySelector('[data-testid="gen-note"]').textContent`)).startsWith('将精读 '));
  await ev(`document.querySelector('[data-testid="generate"]').click()`);
  const sawProgress = await waitFor(`(document.querySelector('[data-testid="run-progress"]')?.textContent || '').includes('正在精读会话') && document.querySelector('[data-testid="run-progress"]').textContent.includes(' / ')`, 4000);
  const newReport = await waitFor(`(()=>{const id=document.querySelector('[data-testid="report"]')?.dataset.report||'';return !document.querySelector('[data-testid="run-progress"]') && id.startsWith('r-') && id!=='r-latest' && id!=='r-prev' && document.querySelectorAll('[data-testid="report-period"] option').length === 3})()`, 15000);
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
  await ev(`localStorage.removeItem('tokendot.insightPreviewSeen')`);
  await c.send('Page.reload');
  await waitFor(`!!document.querySelector('[data-testid="retention"]')`);
  // Sets a field the way React sees typing (native setter, then an input event), independent of focus.
  const typeInto = (sel, text) =>
    ev(`(()=>{const e=document.querySelector(${JSON.stringify(sel)});const set=Object.getOwnPropertyDescriptor(HTMLInputElement.prototype,'value').set;e.focus();set.call(e,${JSON.stringify(text)});e.dispatchEvent(new Event('input',{bubbles:true}));return e.value})()`);
  await typeInto('[data-testid="retention"]', '0');
  const putsBefore = await ev(`performance.getEntriesByType('resource').filter(e=>e.name.endsWith('/api/v1/settings')).length`);
  await ev(`document.querySelector('[data-testid="save-general"]').click()`);
  const clientErr = await waitFor(`(document.querySelector('[data-section="general"] .save-error')?.textContent || '').includes('1 到 120')`);
  check('保留月数超出范围时就地说明，不发请求', clientErr && (await ev(`performance.getEntriesByType('resource').filter(e=>e.name.endsWith('/api/v1/settings')).length`)) === putsBefore);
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
  const pv = await waitFor(`(document.querySelector('[data-testid="preview"] .digest')?.textContent || '').includes('[redacted]') && document.querySelector('[data-testid="preview"] .sub').textContent.includes('Anthropic') && document.querySelector('[data-testid="preview"] .sub').textContent.includes('2 处')`);
  const unlocked = await waitFor(`document.querySelector('[data-testid="insight-switch"]').disabled === false`);
  check('看过发送内容之前开关锁着，看过之后才能打开', locked.dis && locked.why.includes('查看会发送什么') && pv && unlocked, JSON.stringify(locked));
  await ev(`document.querySelector('[data-testid="insight-switch"]').click()`);
  await ev(`document.querySelector('[data-testid="save-insight"]').click()`);
  const insightSaved = await waitFor(`!!document.querySelector('[data-section="insight"] .save-ok')`);
  await navigate(base + '/?insight=off#/report');
  check('打开模型分析后报告页可以生成', insightSaved && (await waitFor(`document.querySelector('[data-testid="generate"]')?.disabled === false`)));
  await navigate(base + '/?insight=off#/settings');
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
  check('设置页的顺序：通用、模型分析、Claude Code 额度、价格表、数据', JSON.stringify(await ev(`[...document.querySelectorAll('[data-section]')].map(s=>s.dataset.section)`)) === '["general","insight","limits","prices","data"]');
  check('设置页显示服务端保存的语言，而不是本地旧值', await waitFor(`document.querySelector('[data-testid="lang"]').value === 'en' && document.querySelector('main h1').textContent === 'Settings'`), await ev(`document.querySelector('[data-testid="lang"]').value`));
  await control('reset=1');

  check('全程没有脚本错误', c.errors.length === 0, c.errors.join(' ; '));

  // ---- screenshots ----
  const pages = [
    ['usage', ''],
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
        await go(hash);
        await waitFor(`!!document.querySelector('main h1') && !document.querySelector('[aria-busy="true"]') && !document.querySelector('.sk')`, 6000);
        if (name === 'session' || name === 'trace') {
          await ev(`document.querySelector('tr[data-session-id]').click()`);
          await waitFor(`!!document.querySelector('.turn-msg')`);
        }
        if (name === 'trace') {
          await ev(`document.querySelector('.turn-open').click()`);
          await waitFor(`!!document.querySelector('[data-testid="span-detail"] .span-io')`);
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
