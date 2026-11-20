// How a session's context grows turn by turn: one small line, drops mark
// compactions. Sized to the drawer; no interaction beyond a title per point.
import { fmtTok, fmtTokTick } from '../lib/format';
import { niceScale } from '../lib/scale';

const W = 520, H = 96, ML = 40, MR = 8, MT = 6, MB = 18;

export function ContextLine({ values, label, turnLabel }: { values: number[]; label: string; turnLabel: (i: number, v: string) => string }) {
  if (values.length === 0) return null;
  const scale = niceScale(Math.max(...values), true);
  const iw = W - ML - MR, ih = H - MT - MB;
  const X = (i: number) => ML + (values.length === 1 ? iw / 2 : (iw * i) / (values.length - 1));
  const Y = (v: number) => MT + ih - (v / scale.top) * ih;
  const d = values.map((v, i) => (i ? 'L' : 'M') + X(i).toFixed(1) + ' ' + Y(v).toFixed(1)).join('');
  const last = values.length - 1;
  // A handful of evenly spaced turn numbers is enough to read position.
  const step = Math.max(1, Math.ceil(values.length / 6));
  const xt = values.map((_, i) => i).filter(i => i % step === 0 || i === last);
  if (xt.length > 1 && xt[xt.length - 1]! - xt[xt.length - 2]! < step / 2) xt.splice(xt.length - 2, 1);
  return (
    <svg className="context-line" viewBox={`0 0 ${W} ${H}`} role="img" aria-label={label}>
      {scale.ticks.map(v => (
        <g key={v}>
          <line x1={ML} x2={ML + iw} y1={Y(v)} y2={Y(v)} stroke={v === 0 ? 'var(--axis)' : 'var(--grid)'} strokeWidth={1} />
          <text x={ML - 6} y={Y(v) + 4} textAnchor="end" className="axis-text">
            {fmtTokTick(v)}
          </text>
        </g>
      ))}
      {xt.map(i => (
        <text key={i} x={X(i)} y={H - 4} textAnchor="middle" className="axis-text">
          {i + 1}
        </text>
      ))}
      <path d={d} fill="none" stroke="var(--ink)" strokeWidth={2} strokeLinejoin="round" strokeLinecap="round" />
      {values.map((v, i) => (
        <circle key={i} cx={X(i)} cy={Y(v)} r={6} fill="transparent">
          <title>{turnLabel(i + 1, fmtTok(v))}</title>
        </circle>
      ))}
      <circle cx={X(last)} cy={Y(values[last]!)} r={4} fill="var(--ink)" stroke="var(--raised)" strokeWidth={2} />
    </svg>
  );
}
