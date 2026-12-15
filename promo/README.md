# TokenDot promo films

**X-ray your coding agents.**

A request can spend seconds in transit before the first token arrives. In this Claude Code example, large requests wait 3.5 times as long as small ones, even though generation speed holds steady. TokenDot suggests checking the upload connection.

[![The TokenDot sphere turns into a usage chart](covers/TokenDot-en.jpg)](https://tokendot.app/)

## Choose a cut

- **Full film · 58 seconds.** Follow a failed test through a turn trace, check the latency distribution and investigate slow uploads. The film also shows cache misses, weekly Insights and plan limits.
- **Upload diagnosis · 20 seconds.** Compare the wait for the first token on small and large requests, see the estimated delay per MB and try a different network or check the proxy.
- **Trace · 20 seconds.** Inspect the failed Bash call, then compare it with the last 30 days of errors and latency.

| Language and layout | Full film | Upload diagnosis | Trace | Cover |
| --- | --- | --- | --- | --- |
| English · 1920 × 1080 | `TokenDot-en.mp4` | `share/TokenDot-en-upload-20s.mp4` | `share/TokenDot-en-20s.mp4` | [JPG](covers/TokenDot-en.jpg) |
| Chinese · 1920 × 1080 | `TokenDot-zh.mp4` | `share/TokenDot-zh-upload-20s.mp4` | `share/TokenDot-zh-20s.mp4` | [JPG](covers/TokenDot-zh.jpg) |
| Chinese · 1080 × 1920 | `TokenDot-zh-vertical.mp4` | `share/TokenDot-zh-vertical-upload-20s.mp4` | `share/TokenDot-zh-vertical-20s.mp4` | [JPG](covers/TokenDot-zh-vertical.jpg) |

Each film works on mute and has an original instrumental score and sound effects. Full films run at 60 fps. The short cuts and [720p copies](#covers-and-720p-copies) run at 30 fps. All MP4s use H.264 High Profile, YUV 4:2:0, BT.709, stereo AAC at 48 kHz and a front-loaded index. The repository contains the render source, sample assets and covers. MP4s are generated locally to keep clones small.

## Storyboard

| Time | Full film |
| --- | --- |
| 0–4 s | The sphere becomes 30 days of usage bars. Select a model and follow its blue dot into the trace. |
| 4–10 s | A 63-second turn contains a model request and five tool calls. The second Bash call fails after 4.2 seconds. The test expected three rows but the query returned two. |
| 10–14 s | The marker lands on the Bash group in Quality. The sample API error rate is 0.6% and the tool failure rate is 2.8%. Each error links to its session. |
| 14–18 s | Compare P50, P90 and P99 for the model and Bash. The failed call exceeded the 30-day Bash P99 of 2.9 seconds. |
| 18–21 s | Separate time to first token from generation speed. The sample medians are 2.4 seconds and 86 tokens per second. |
| 21–30 s | Compare requests to the same model at the same reasoning effort. Time to first token grows with request size. Uploads may account for about 1.2 seconds of additional wait per MB. |
| 30–36 s | Six prompt cache rebuilds after idle gaps account for about 2.1M uncached input tokens. Findings links one 520K-token miss to its session. |
| 36–44 s | Weekly Insights recommends a change to `CLAUDE.md` after two cases of rework. The next report rechecks the share of sessions with unchecked edits. |
| 44–50 s | Check 5-hour and weekly limits for Claude Code and Codex in the menu bar. The panel then highlights global reset alerts for Codex and Gemini. |
| 50–58 s | The six supported coding agents surround the app icon. Local statistics require no API key. The film closes with the website and desktop platforms. |

## What the examples show

- All numbers are illustrative. The film combines [sample screenshots](../site/assets/shots/) with animated details and comparisons. Actual timings vary with workload and connection.
- [Trace data](src/media/trace.json) comes from [MockStore](../web/mock/data.ts) with the clock fixed at 11:11 on December 13, 2026 in Singapore. The selected session is `cc-22656b50`, turn 19. The comparison covers November 14 through December 13. Each row of the [span table](../web/src/pages/usage/SpanTable.tsx) is enlarged with bars scaled to that row’s P99. The [model speed view](../web/src/pages/usage/ModelSpeedBlock.tsx) uses the available timing samples for each metric.
- The [upload estimate](../internal/store/upload.go) compares cache hits in Claude Code with request sizes under 0.5 MB and at least 2 MB. The [upload panel](../web/src/pages/usage/UploadBlock.tsx) reports the median extra wait per MB and offers a next step. The film redraws the trend and highlights a day at 2.7 seconds per MB. Longer contexts can contribute to the wait. The estimate covers the whole upload path and cannot identify a specific slow hop.
- The [sample finding](../web/mock/findings.ts) counts uncached input. Potential savings depend on the task. The [sample report](../web/mock/insight.ts) illustrates optional model analysis, which is off by default. Generating a report sends summaries to the selected provider through the user's `claude` or `codex` CLI. See [Your data](../README.md#your-data).
- The tray follows [PopoverPage](../web/src/pages/popover/PopoverPage.tsx) and the [sample quota responses](../web/mock/plugin.ts). The [four agent marks](src/media/agents/) use the Simple Icons (CC0) paths, colors and view boxes from [AgentLogo.tsx](../web/src/pages/popover/AgentLogo.tsx). Claude Code limits require [status line setup](../README.md#claude-code-plan-limits). The panel also shows Gemini in Antigravity and, when enabled, Kimi Code. [Codex Reset](https://codex-reset.com/) and [NextReset](https://nextreset.org/) track announcements. A notice can precede an account's actual reset.

## Render the films

Use macOS with the PingFang SC and Helvetica Neue system fonts, `uv`, and FFmpeg with `libx264`. The first run prepares the Python environment declared in [render.py](src/render.py). The renderer uses bundled assets and never opens a TokenDot database or runs a coding agent.

Run from the repository root. Each command replaces its output file by default. Use `--out` to choose a different directory.

```sh
uv run promo/src/render.py
uv run promo/src/render.py --portrait
uv run promo/src/render.py --lang en

for cut in --upload-cut --teaser; do
  uv run promo/src/render.py "$cut" --fps 30 --out promo/share
  uv run promo/src/render.py "$cut" --fps 30 --portrait --out promo/share
  uv run promo/src/render.py "$cut" --fps 30 --lang en --out promo/share
done
```

[film.py](src/film.py) draws the scenes, [timing.py](src/timing.py) defines the cuts and [sound.py](src/sound.py) synthesizes the score and sound effects. To check the app icon beside the TokenDot name, the upload suggestion and the tray marks, render stills in a separate preview directory.

```sh
uv run promo/src/render.py --still 0.87 2.5 3.6 5.1 23.5 25.7 28 46 52 56 --out /tmp/tokendot-stills
uv run promo/src/render.py --proof --short 540 --fps 30 --upload-cut --out /tmp/tokendot-preview
```

## Covers and 720p copies

Render the covers as stills so the scan line stays sharp. Make the smaller videos from the full landscape films.

```sh
cd promo
mkdir -p covers share
stills=$(mktemp -d)
uv run src/render.py --still 0.87 --out "$stills"
uv run src/render.py --portrait --still 0.87 --out "$stills"
uv run src/render.py --lang en --still 0.87 --out "$stills"
for name in TokenDot-zh TokenDot-en TokenDot-zh-vertical; do
  ffmpeg -y -i "$stills/$name-00.87.png" -frames:v 1 -q:v 1 -pix_fmt yuvj444p "covers/$name.jpg"
done
for lang in zh en; do
  ffmpeg -y -i "TokenDot-$lang.mp4" \
    -vf 'fps=30,scale=1280:720:flags=lanczos:in_color_matrix=bt709:out_color_matrix=bt709' \
    -c:v libx264 -pix_fmt yuv420p -crf 22 -profile:v high -preset slow -threads 4 \
    -g 60 -movflags +faststart -c:a copy "share/TokenDot-$lang-720p.mp4"
done
```

The website plays the 720p copies and uses the landscape covers as posters. After re-rendering, copy them into `site/` as [site/README.md](../site/README.md#tour-and-film) describes.
