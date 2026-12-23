// The sample sessions mix Chinese and English, as a Chinese-speaking user's
// would. When the language setting is another one, every response swaps that
// Chinese for its version below (English) or in translations.ts (Traditional
// Chinese, Japanese, Korean), so the interface, and the README demo and website
// shots recorded from it, show the sample in the interface's language. Insight
// reports are written in their run's language and are not touched; their Chinese
// text is not listed here.
import { SAMPLES } from './translations';

const LONG_ITEMS = 9;
const LONG_ZH = '第 {n} 条：这里是一段很长的需求说明，用来展示长消息默认折叠、点开后看到全文的效果。';

const PAIRS: [string, string][] = [
  // Release highlights.
  ['在统计页比较不同模型消耗 1% 周额度能用多少 Token。', 'Compare how many tokens each model delivers per 1% of your weekly limit.'],
  ['将模型对比结果保存或复制为图片。', 'Save or copy the comparison as an image.'],
  ['修复了 Codex 重置时间略有变化时，单日用量显示偏高的问题。', 'Fixed inflated daily usage when the Codex reset time shifts slightly.'],
  // Session titles (data.ts TASKS).
  ['修复分页接口返回越界', 'Fix the out-of-range last page in the pagination API'],
  ['给告警规则加批量导入', 'Add bulk import to alert rules'],
  ['排查构建缓存失效', 'Find out why the build cache misses'],
  ['写数据迁移脚本', 'Write the data migration script'],
  ['重构配置加载逻辑', 'Refactor how config is loaded'],
  ['给列表页加筛选条件', 'Add filters to the list page'],
  ['调研消息队列替换方案', 'Compare replacements for the message queue'],
  ['拆分过长的处理函数', 'Split up the overlong handler'],
  ['排查偶发的 502', 'Track down the occasional 502'],
  // Follow-up prompts, the long prompt, replies and a masked secret (data.ts).
  ['继续', 'Go on'],
  ['测试失败了，看一下报错', 'The tests failed, look at the error'],
  ['把改动的地方再精简一下', 'Trim the change down a bit more'],
  ['这个方案可以，开始改吧', 'The plan looks good, go ahead'],
  ['提交前再检查一遍边界条件', 'Check the edge cases again before committing'],
  [LONG_ZH, 'Item {n}: a long requirement, here to show that a long message starts collapsed and opens to its full text.'],
  ['请求被限流，这一轮没有完成。', 'The request was rate limited, so this turn did not finish.'],
  ['改好了。测试全部通过，改动在 internal/store/query.go 和对应的测试里。', 'Done. All tests pass; the change is in internal/store/query.go and its tests.'],
  ['已经按方案拆成三个函数，行为不变，原有测试都通过。', 'Split it into three functions as planned. Behavior is unchanged and the existing tests pass.'],
  ['用这个连接串跑一下迁移：', 'Run the migration with this connection string: '],
  ['先看一下相关的代码，再决定怎么改。', 'Let me read the related code before deciding how to change it.'],
  // A finding ignored with a reason (findings.ts).
  ['长任务本来就要这样跑', 'Long tasks are meant to run this way'],
  // The digest that model analysis would send, and quotes in a report (insight.ts).
  ['分页接口在最后一页返回越界，复现：GET /api/v1/alerts?page=12&limit=50 返回 500。日志里是 index out of range [50] with length 37。修一下并补测试。', 'The pagination API goes out of range on the last page. To reproduce: GET /api/v1/alerts?page=12&limit=50 returns 500. The log says index out of range [50] with length 37. Fix it and add a test.'],
  ['已修复 pagination.go 第 88 行的边界判断，新增 TestPaginateLastPage，go test ./... 通过。', 'Fixed the bounds check on line 88 of pagination.go and added TestPaginateLastPage; go test ./... passes.'],
  ['顺便看下为什么本地连测试库要带 password=[redacted]，改成读环境变量', 'Also see why the local test database needs password=[redacted], and read it from an environment variable instead'],
  ['改为读取 TEST_DB_PASSWORD，README 已更新。', 'It now reads TEST_DB_PASSWORD, and the README is updated.'],
  ['push 吧，token 用 [redacted]', 'Push it, the token is [redacted]'],
  ['已推送到 fix/pagination-bound。', 'Pushed to fix/pagination-bound.'],
  ['先确认一下现有的分页逻辑再改', 'Check how pagination works now before changing it'],
  ['改完跑一下 go test ./...', 'Run go test ./... when you are done'],
  ['只动 handler，不要改存储层', 'Only touch the handler, leave the storage layer alone'],
  ['这个结论有依据吗？贴一下日志', 'What is that based on? Paste the log'],
  // Eval sets, a task's request and the judge's reasons (evals.ts).
  ['我的日常开发任务', 'My everyday tasks'],
  ['近 30 天里简单、一般、复杂各 5 个任务', '5 simple, 5 medium and 5 complex tasks from the last 30 days'],
  ['历史错题集', 'Tasks I had to correct'],
  ['我纠正过 3 次以上的任务', 'Tasks where I stepped in three times or more'],
  ['最后一页的数量不足一页时，分页接口返回 500，日志里是下标越界。请修好它：最后一页应该返回剩下的条目。只改 handler，不要动存储层，并补上测试。', 'When the last page is not full, the pagination API returns 500 and the log says index out of range. Fix it: the last page should return the items that are left. Only change the handler, not the storage layer, and add a test.'],
  ['只处理了空列表，最后一页仍然越界', 'Handles only the empty list, so the last page still goes out of range'],
  ['改动了存储层', 'Changes the storage layer'],
  ['两份改动都修好了越界。B 补了最后一页的测试，A 没有测试，所以 B 更好。', 'Both changes fix the range error. B adds a test for the last page and A has none, so B is better.'],
  ['两份改动的行为一致。A 带了测试，改动也更小，所以 A 更好。', 'Both changes behave the same. A comes with a test and is smaller, so A is better.'],
];

const range = (from: number, to: number) => String.fromCharCode(from) + '-' + String.fromCharCode(to);
/** CJK ideographs and the full-width punctuation that goes with them. */
export const CJK = new RegExp(`[${range(0x3000, 0x303f)}${range(0x4e00, 0x9fff)}${range(0xff00, 0xffef)}]`);

/** The Chinese phrases the sample uses; the long prompt is a template with "{n}" for its item number. */
export const SAMPLE_PHRASES: string[] = PAIRS.map(([zh]) => zh);

interface Table {
  re: RegExp;
  to: Map<string, string>;
}

const escape = (s: string) => s.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');

function table(version: (zh: string) => string | undefined): Table {
  const to = new Map<string, string>();
  for (const zh of SAMPLE_PHRASES) {
    const v = version(zh);
    if (v == null) continue;
    if (zh === LONG_ZH) for (let i = 1; i <= LONG_ITEMS; i++) to.set(zh.replace('{n}', String(i)), v.replace('{n}', String(i)));
    else to.set(zh, v);
  }
  // Longest first, so a sentence is replaced before a shorter phrase inside it; one pass, so a
  // replacement is never matched again.
  const keys = [...to.keys()].sort((a, b) => b.length - a.length);
  return { re: new RegExp(keys.map(escape).join('|'), 'g'), to };
}

const english = new Map(PAIRS);
const TABLES: Record<string, Table> = {
  en: table(zh => english.get(zh)),
  ...Object.fromEntries(Object.entries(SAMPLES).map(([lang, t]) => [lang, table(zh => t.pairs[zh])])),
};

/** The string with every listed Chinese phrase in it replaced by its version in `lang`; Simplified Chinese stays as it is. */
export function translateSample(s: string, lang: string): string {
  const t = TABLES[lang];
  if (!t || !CJK.test(s)) return s;
  return s.replace(t.re, m => t.to.get(m) ?? m);
}

/** A JSON.stringify replacer that applies translateSample to every string value, or undefined when nothing changes. */
export function sampleReplacer(lang: string): ((key: string, value: unknown) => unknown) | undefined {
  if (!TABLES[lang]) return undefined;
  return (_key, value) => (typeof value === 'string' ? translateSample(value, lang) : value);
}

/** The string with every listed Chinese phrase in it replaced by its English version. */
export function toEnglish(s: string): string {
  return translateSample(s, 'en');
}

/** A JSON.stringify replacer that applies toEnglish to every string value. */
export const englishReplacer = sampleReplacer('en')!;
