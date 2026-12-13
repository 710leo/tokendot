# TokenDot promo video

**X-ray your coding agents.** · 50 seconds · Original instrumental score and sound effects · No voice-over

| Version | Video | Resolution | Frame rate | Size | Cover |
| --- | --- | --- | --- | --- | --- |
| English | Landscape `TokenDot-en.mp4` | 1920 × 1080 | 60 fps | 38.3 MB | [JPG](covers/TokenDot-en.jpg) |
| Chinese | Landscape `TokenDot-zh.mp4` | 1920 × 1080 | 60 fps | 38.3 MB | [JPG](covers/TokenDot-zh.jpg) |
| Chinese | Portrait `TokenDot-zh-vertical.mp4` | 1080 × 1920 | 60 fps | 36.8 MB | [JPG](covers/TokenDot-zh-vertical.jpg) |
| Web and chat | `share/TokenDot-en-720p.mp4` · `share/TokenDot-zh-720p.mp4` | 1280 × 720 | 30 fps | 9.4 MB each | Use the landscape covers |

The MP4 files are not stored in the repository, to keep clones small. [Render the video](#render-the-video) and [rebuild the smaller videos](#rebuild-covers-and-smaller-videos) to produce them; the covers are committed.

All versions use H.264 High Profile video (YUV 4:2:0, BT.709) and stereo AAC audio at 48 kHz. Playback can start while the MP4 downloads. The end card shows the product name, tagline and supported platforms. When sharing the video, you can link to the [installation instructions](../README.md#install) in your post.

## Visual concept

The film follows a developer from a single cache miss to a weekly review. The **Findings** page links a cache miss to a long conversation and suggests starting fresh with a short summary. The **Insights** report explains why the developer had to redo work and how to check whether a new habit helps.

The dot in the TokenDot logo becomes a rotating sphere of particles. As a scan passes over the sphere, the particles take on the chart colors and settle into a 30-day bar chart. The camera moves from the chart to a single model request. Six translucent layers represent six prompt cache rebuilds. In the closing shot, the dots form a lock around the app icon.

## Storyboard

| Time | On screen |
| --- | --- |
| 0–4 s | Claude Code, Codex, Antigravity and Kimi Code appear below the TokenDot logo and tagline. |
| 4–12 s | Charts show 30 days of token usage and estimated cost by model, followed by the median (P50) and 90th percentile (P90) of turn time. |
| 12–16 s | A close-up shows a single turn, the duration of one model request and the time to first token. |
| 16–24 s | Over seven days, the prompt cache was rebuilt six times after idle periods. About 2.1M input tokens missed the cache. The camera traces one 520K-token miss to the session where the model had to process old messages again. |
| 24–30 s | Before signing off, ask the agent to summarize what it finished and what to do next. The next day, paste those two lines into a new session to avoid resending the whole conversation. |
| 30–34 s | Select **Generate report** in **Insights**. The sample report links two cases of rework to skipped checks. Of the sessions that changed code, 57% ran no checks. |
| 34–38 s | The report suggests adding a rule to `CLAUDE.md` to run tests and report the results after edits. The next report will check the same percentage again. |
| 38–43 s | The menu bar panel shows 59% of the Codex weekly limit used and an alert about an upcoming global reset. |
| 43–50 s | TokenDot reads local session files without changing them. Usage statistics are computed on the machine and need no API key. The end card lists macOS, Windows and Linux. |

## Assets and sample data

The English and Chinese versions show different sample turns at 12–16 seconds.

| Version | Turn time | Model request time | Time to first token |
| --- | --- | --- | --- |
| English | 12 s | 1.7 s | 646 ms |
| Chinese | 26 s | 2.7 s | 1.2 s |

- The film uses the project's [sample screenshots](../site/assets/shots/), [English Findings screen](../docs/images/findings.png) and [app icon](../desktop/src-tauri/icons/app-source.png). The [media directory](src/media/) contains the exact copies used for rendering.
- The menu bar panel was redrawn from the [website example](../site/index.html). The two-line summaries are fictional examples of how to resume work manually in a new session. All usage figures come from sample data.
- The [sample finding](../web/mock/findings.ts) counts 2,140,000 input tokens that missed the cache, rounded to 2.1M on screen. Potential savings depend on the task. Cost estimates use API list prices.
- The [English](src/media/en/insights.webp) and [Chinese](src/media/zh/insights.webp) report screenshots show the first three highlights and suggestions. The animation enlarges the first example from the [sample report](../web/mock/insight.ts). Each dot in the enlarged chart represents one percentage point.
- **Model analysis is off by default.** Once on, it runs only when you click **Generate report**. The `claude` or `codex` command you pick in Settings reads summaries of your Claude Code and Codex sessions from the last seven days (all of them by default, or a sample of 4 to 30) and sends them to its provider: OpenAI for `codex`, Anthropic for `claude`. [Your data](../README.md#your-data) explains what the summaries include and how the analysis uses your plan.

## Render the video

Use macOS with the PingFang SC and Helvetica Neue system fonts. Install `uv` and a build of `ffmpeg` with `libx264`. On the first run, `uv` prepares the Python environment specified in [render.py](src/render.py). Rendering uses the bundled assets and requires no running app, web server or user database.

Run these commands from the repository root to render the Chinese landscape, Chinese portrait and English landscape versions, in that order. Each command overwrites the corresponding MP4 in `promo/` by default.

```sh
uv run promo/src/render.py
uv run promo/src/render.py --portrait
uv run promo/src/render.py --lang en
```

### Edit and preview scenes

In [film.py](src/film.py), `draw` selects the scenes. Edit `intro`, `stats`, `session`, `cache_stack`, `finding`, `handover`, `insights`, `tray` or `outro` to change a shot. [timing.py](src/timing.py) keeps the scene changes in sync with the score, clicks and transitions synthesized by [sound.py](src/sound.py).

The first command saves still frames at selected timestamps in seconds. The second renders a 30 fps preview of the cache, handover and Insights scenes from 16 to 38 seconds. Both write to separate preview directories.

```sh
uv run promo/src/render.py --still 2.43 6.8 14.6 22.5 25.8 28.8 31.5 33.4 36.7 41.8 48.5 --out /tmp/tokendot-stills
uv run promo/src/render.py --proof --short 540 --fps 30 --start 16 --stop 38 --out /tmp/tokendot-cut
```

### Rebuild covers and smaller videos

From the repository root, run the following commands to extract the covers at 2.43 seconds and create the 720p versions from the landscape videos.

```sh
cd promo
mkdir -p covers share
for name in TokenDot-zh TokenDot-en TokenDot-zh-vertical; do
  ffmpeg -y -ss 2.43 -i "$name.mp4" -frames:v 1 -q:v 1 -pix_fmt yuvj444p "covers/$name.jpg"
done
for lang in zh en; do
  ffmpeg -y -i "TokenDot-$lang.mp4" \
    -vf 'fps=30,scale=1280:720:flags=lanczos:in_color_matrix=bt709:out_color_matrix=bt709' \
    -c:v libx264 -pix_fmt yuv420p -crf 22 -profile:v high -preset slow -threads 5 \
    -g 60 -movflags +faststart -c:a copy "share/TokenDot-$lang-720p.mp4"
done
```
