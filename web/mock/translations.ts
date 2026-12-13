// The sample's Chinese text in Traditional Chinese, Japanese and Korean, kept as JSON so the
// README and website recording scripts can read them too. Each file has
//   pairs:   every Chinese phrase english.ts lists, with its version in the language;
//   insight: the sample report's highlights, reasons by dimension, and suggestions in the
//            order of insight.ts's Chinese ones.
import type { DimensionId } from '../src/lib/api-types';
import ja from './samples/ja.json';
import ko from './samples/ko.json';
import zhHant from './samples/zh-Hant.json';

export type SampleLang = 'zh-Hant' | 'ja' | 'ko';

export interface SampleText {
  pairs: Record<string, string>;
  insight: { highlights: string[]; reasons: Record<DimensionId, string>; suggestions: string[] };
}

export const SAMPLES: Record<SampleLang, SampleText> = { 'zh-Hant': zhHant, ja, ko };
