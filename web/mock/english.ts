// The sample sessions mix Chinese and English, as a Chinese-speaking user's
// would. When the language setting is English, every response swaps that
// Chinese for the English below, so the English interface, and the README demo
// recorded from it, shows no Chinese. Insight reports are written in their run's
// language and are not touched; their Chinese text is not listed here.

const LONG_ITEMS = 9;

const PAIRS: [string, string][] = [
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
  ...Array.from({ length: LONG_ITEMS }, (_, i): [string, string] => [
    `第 ${i + 1} 条：这里是一段很长的需求说明，用来展示长消息默认折叠、点开后看到全文的效果。`,
    `Item ${i + 1}: a long requirement, here to show that a long message starts collapsed and opens to its full text.`,
  ]),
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
];

// Longest first, so a sentence is replaced before a shorter phrase inside it.
PAIRS.sort((a, b) => b[0].length - a[0].length);

const range = (from: number, to: number) => String.fromCharCode(from) + '-' + String.fromCharCode(to);
/** CJK ideographs and the full-width punctuation that goes with them. */
export const CJK = new RegExp(`[${range(0x3000, 0x303f)}${range(0x4e00, 0x9fff)}${range(0xff00, 0xffef)}]`);

/** The string with every listed Chinese phrase in it replaced by its English version. */
export function toEnglish(s: string): string {
  if (!CJK.test(s)) return s;
  for (const [zh, en] of PAIRS) if (s.includes(zh)) s = s.split(zh).join(en);
  return s;
}

/** A JSON.stringify replacer that applies toEnglish to every string value. */
export function englishReplacer(_key: string, value: unknown): unknown {
  return typeof value === 'string' ? toEnglish(value) : value;
}
