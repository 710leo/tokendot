# TokenDot promo video

**X-ray your coding agents.** · 40 seconds · Original instrumental score and sound effects · No voice-over

| Version | Video | Resolution | Frame rate | Size | Cover |
| --- | --- | --- | --- | --- | --- |
| English | [Landscape](TokenDot-en.mp4) | 1920 × 1080 | 60 fps | 34.7 MB | [JPG](covers/TokenDot-en.jpg) |
| Chinese | [Landscape](TokenDot-zh.mp4) | 1920 × 1080 | 60 fps | 34.7 MB | [JPG](covers/TokenDot-zh.jpg) |
| Chinese | [Portrait](TokenDot-zh-vertical.mp4) | 1080 × 1920 | 60 fps | 33.1 MB | [JPG](covers/TokenDot-zh-vertical.jpg) |
| Web and chat | [English](share/TokenDot-en-720p.mp4) · [Chinese](share/TokenDot-zh-720p.mp4) | 1280 × 720 | 30 fps | 8.3 MB each | Use the landscape covers |

All versions use H.264 High Profile video (YUV 4:2:0, BT.709) and stereo AAC audio at 48 kHz. Playback can start while the MP4 downloads. The end card shows the product name, tagline and supported platforms. When sharing the video, you can link to the [installation instructions](../README.md#install) in your post.

## Visual concept

The film traces a cache miss back to a session and shows how to use a handover note to resume work after a break.

The dot in the TokenDot logo becomes a rotating sphere of particles. As a scan passes over the sphere, the particles take on the chart colors and settle into a 30-day bar chart. The camera moves from the chart to a single model request. Six translucent layers represent six prompt cache rebuilds. In the closing shot, the dots form a lock around the app icon.

## Storyboard

| Time | On screen |
| --- | --- |
| 0–4 s | Claude Code, Codex, Antigravity and Kimi Code appear below the TokenDot logo and tagline. |
| 4–12 s | Charts show 30 days of token usage and estimated cost by model, followed by the median (P50) and 90th percentile (P90) of turn time. |
| 12–16 s | A close-up shows a single turn, the duration of one model request and the time to first token. |
| 16–24 s | The prompt cache was rebuilt six times in seven days after idle periods. About 2.1M input tokens missed the cache. The camera follows one 520K-token cache miss back to its session. |
| 24–28 s | Before a break, ask the agent for a handover note and copy it. Paste the note into a new session when you return. |
| 28–33 s | The menu bar panel shows 59% of the Codex weekly limit used and an alert about an upcoming global reset. |
| 33–40 s | TokenDot reads local session files without changing them. It keeps prompts and replies out of its database and needs no API key for usage statistics. The end card lists macOS, Windows and Linux. |

## Assets and sample data

The English and Chinese versions show different sample turns at 12–16 seconds.

| Version | Turn time | Model request time | Time to first token |
| --- | --- | --- | --- |
| English | 12 s | 1.7 s | 646 ms |
| Chinese | 26 s | 2.7 s | 1.2 s |

- The film uses the project's [sample screenshots](../site/assets/shots/), [English Findings screen](../docs/images/findings.png) and [app icon](../desktop/src-tauri/icons/app-source.png). The [media directory](src/media/) contains the exact copies used for rendering.
- The menu bar panel was redrawn from the [website example](../site/index.html). The close-ups and translucent layers illustrate the data. The handover note is fictional, and all usage figures come from sample data.
- The [sample finding](../web/mock/findings.ts) counts 2,140,000 input tokens that missed the cache, rounded to 2.1M on screen. Potential savings depend on the task. Cost estimates use API list prices.
- [Your data](../README.md#your-data) explains when TokenDot connects to the internet for features such as update checks, reset reminders and optional model analysis.

## Render the video

Use macOS with the PingFang SC and Helvetica Neue system fonts. Install `uv` and a build of `ffmpeg` with `libx264`. On the first run, `uv` prepares the Python environment specified in [render.py](src/render.py). Rendering uses the bundled assets and requires no running app, web server or user database.

Run these commands from the repository root to render the Chinese landscape, Chinese portrait and English landscape versions, in that order. Each command overwrites the corresponding MP4 in `promo/` by default.

```sh
uv run promo/src/render.py
uv run promo/src/render.py --portrait
uv run promo/src/render.py --lang en
```

### Edit and preview scenes

In [film.py](src/film.py), `draw` sets the timing for each scene. Edit `intro`, `stats`, `session`, `cache_stack`, `finding`, `note`, `tray` or `outro` to change a shot. [sound.py](src/sound.py) synthesizes the score, clicks and transition sounds.

The first command saves still frames at selected timestamps in seconds. The second renders a 30 fps preview of the cache and handover scenes from 16 to 28 seconds. Both write to separate preview directories.

```sh
uv run promo/src/render.py --still 2.43 6.8 14.6 22.5 31.8 38.5 --out /tmp/tokendot-stills
uv run promo/src/render.py --proof --short 540 --fps 30 --start 16 --stop 28 --out /tmp/tokendot-cut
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
