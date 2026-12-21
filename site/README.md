# TokenDot website

A static site with no build step: a home page and an app privacy page in each language (`index.html` and `privacy/index.html` in English; the same two under `zh/` for Simplified Chinese, `zh-hant/` for Traditional Chinese, `ja/` for Japanese and `ko/` for Korean), English and Simplified Chinese guides, `404.html`, two stylesheets (`styles.css` and `guides.css`) and two scripts (`site.js`, and `analytics.js` for Google Analytics). The folder is uploaded to Cloudflare Pages as it is. Apart from Google Analytics, the pages request nothing from other origins; `_headers` sets a Content-Security-Policy that allows only Google's tag and the addresses it sends to, so there are no inline scripts or `style` attributes. `site.js` is optional: without it the download buttons point at the install section, the tray panel shows fixed numbers, the language menu (and the WeChat QR code on the Simplified Chinese pages) closes only when its button is clicked again, the tour plays only when its play button is pressed, the film link opens the video file and the Homebrew command has no copy button (a click on it selects it).

## Preview

```sh
python3 -m http.server -d site 8000
```

Then open <http://127.0.0.1:8000/>. Opening `index.html` directly also works, except that the language links point at folders (`./ja/`, `../`), which only a server turns into pages. `404.html` uses root paths (`/styles.css`), because Pages serves it for missing pages at any depth, so it only looks right through a server.

## Screenshots

The screenshots in `assets/shots/<lang>/` (`en`, `zh`, `zh-hant`, `ja`, `ko`) come from the e2e build with its built-in sample data, never from a real database:

```sh
cd web
pnpm build:e2e
node e2e/site-shots.mjs /tmp/tokendot-site-shots ../site/assets/shots
```

The first argument is where the PNGs go; with the second, each one is also converted with `cwebp` (which must be on `PATH`) and the script reports any WebP over 180 KB. A third argument such as `ja,ko` takes only those languages. The sample sessions are written in Chinese and English; in the other languages the mock shows its Chinese in that language (`web/mock/samples/`). The sample data follows the clock, so the times in the shots are the time the script ran.

Each shot is a crop of the blocks its feature row talks about, without the app's sidebar or page header, so that it shows at close to actual size in the 715 px image column. The script prints every image's size in pixels; when one changes, update the `width` and `height` of its `<img>` in every page. The READMEs open with each language's `limit-yield.webp` from here.

The tour videos and their posters are converted from the README's animations:

```sh
for l in en zh zh-hant ja ko; do
  src=docs/images/demo-$l.gif; [ $l = en ] && src=docs/images/demo.gif
  ffmpeg -y -i $src -vf "fps=25,format=yuv420p" -c:v libx264 -profile:v high -preset veryslow -tune animation -crf 23 -movflags +faststart -an site/assets/tour-$l.mp4
  ffmpeg -y -i $src -frames:v 1 /tmp/tour-$l.png
  cwebp -q 82 -m 6 -sharp_yuv /tmp/tour-$l.png -o site/assets/tour-$l.webp
done
```

The share images (`assets/og-<lang>.png`, 1200×630) show the hero's slogan and tray panel, built from each home page's `<h1>` and tray markup and this stylesheet, and the supported agents, listed in the script (`AGENTS`). Rerun this after changing the hero's tray panel or the agents:

```sh
cd web
node e2e/site-og.mjs
```

The script fails if the tray panel no longer fits the image. `favicon.svg` is drawn after the app icon; `favicon-32.png` and `apple-touch-icon.png` come from `desktop/src-tauri/icons/`.

Assets are cached for 30 days (`_headers`), in browsers and at Cloudflare's edge. A regenerated file keeps its name, so give every reference to it the first 8 characters of its SHA-256, as the stylesheet has (`limits.webp?v=<hash>`, `og-en.png?v=<hash>` in the `og:image`, `twitter:image` and JSON-LD `image`); without it, visitors and link previews may see the old file until the cache expires:

```sh
f=site/assets/shots/en/limits.webp; v=$(shasum -a 256 $f | cut -c1-8)
perl -pi -e "s|(shots/en/limits\.webp)(\?v=[0-9a-f]+)?\"|\$1?v=$v\"|" site/index.html
```

## Tour and film

The tour under the hero has no sound. `site.js` plays it in a loop while at least half of it is on screen, and leaves it paused when the visitor asks for reduced motion or data saving, or pauses it themselves.

The film is the 58-second promo from `promo/` (see [promo/README.md](../promo/README.md)), with sound. The link after the hero's buttons opens it in a dialog, and a link to `#film` (the READMEs use one) opens the dialog when the page loads. The English page and the Traditional Chinese, Japanese and Korean pages play `film-en.mp4`; the Simplified Chinese page plays `film-zh.mp4`. They are the 720p copies of the promo films. Like the promo's other MP4s they are not in the repository, so copy them in before every deploy. The posters (`film-<lang>.webp`) are committed:

```sh
for l in en zh; do
  cp promo/share/TokenDot-$l-720p.mp4 site/assets/film-$l.mp4
  sips -s format png --resampleWidth 1280 promo/covers/TokenDot-$l.jpg --out /tmp/film-$l.png
  cwebp -q 80 -m 6 -sharp_yuv /tmp/film-$l.png -o site/assets/film-$l.webp
done
```

Each file is about 8.5 MB. Cloudflare Pages takes files up to 25 MiB, which is why the site does not use the 1080p film.

## Community links

The header's icon buttons are the language menu, the community link and GitHub. On home and privacy pages the community link goes to the Discord server except on the Simplified Chinese pages (`zh/`), where a WeChat button opens the QR code of the WeChat group (`assets/wechat-qr.png`) instead. On a phone the GitHub button is hidden, as the hero links to GitHub too.

A WeChat group's QR code stops working 7 days after it was generated, and a group of more than 200 members can only be joined by invitation, so the image has to be replaced from time to time. Save the new code cropped to its modules, without a white border (the popover's padding is the quiet zone scanners need), then:

```sh
sips --resampleWidth 480 <new code>.png --out site/assets/wechat-qr.png
```

The `<img>` in `zh/index.html` and `zh/privacy/index.html` shows it 160 px wide; if the new image is not 480×475, update its `height` (a third of the image's height).

## Version number

The version appears in several places in every home page: `data-version` on the `<html>` element, the download links in the install section and in the JSON-LD block's `downloadUrl` (`releases/download/v0.1.0/TokenDot-0.1.0-…`), and the version line under the install section's button (`Version 0.1.0`, `版本 0.1.0`, and the link to the release notes at `releases/tag/v0.1.0`). Releasing a new version means replacing the version string everywhere in those pages, for example:

```sh
grep -n '0\.1\.0' site/index.html site/zh/index.html site/zh-hant/index.html site/ja/index.html site/ko/index.html
perl -pi -e 's/0\.1\.0/0.2.0/g' site/index.html site/zh/index.html site/zh-hant/index.html site/ja/index.html site/ko/index.html
```

The guides pin the version they describe. Only change the byline, publication metadata and source links when reviewing that guide against a new release.

## Guides

`guides/` and `zh/guides/` are static HTML. Each index doubles as a product reference. Keep the two article lists, language switches, contextual links, JSON-LD, and sitemap entries in sync. The compact guide header offers a language switch and a download link. Each guide lists only published translations, with English as `x-default`. Localized home pages without a translated guide link to a labeled fallback.

Keep worked examples distinct from measurements. To verify the timing and cache coverage percentages in `claude-code-slow/`, run its Python snippet at the root of the linked release checkout. It reads the public test summary only. When changing `guides.css`, update its query string in both guide trees with the first eight characters of the new SHA-256.

## Domain

The pages are written for `https://tokendot.app`. The domain appears in the canonical and `hreflang` links, the Open Graph and Twitter tags and the JSON-LD block of every page, in `robots.txt` and in `sitemap.xml`. To move to another domain, replace it in all of them:

```sh
grep -rl 'tokendot\.app' site
```

## Analytics

`analytics.js` loads Google Analytics 4 (measurement ID `G-Z8RD47N3V9`) on `tokendot.app` only, so a local server or a Pages preview URL sends nothing. Every page loads it right after the stylesheet, `404.html` included. In Google Analytics, enhanced measurement is on except for page views from browser history changes, which a site of separate pages does not need, and Google signals is off.

## Deploy

Check that the film files are in place (see Tour and film): `ls site/assets/film-*.mp4` lists two files. Then upload the folder with Wrangler, for example:

```sh
npx wrangler pages deploy site --project-name <project> --branch main
```

Every page links the stylesheet as `styles.css?v=<hash>`, the first 8 characters of its SHA-256. The domain's Browser Cache TTL can keep `styles.css` in browsers for hours whatever `_headers` says, so after changing the stylesheet, update the hash in every page before uploading, or returning visitors keep the old styles:

```sh
v=$(shasum -a 256 site/styles.css | cut -c1-8)
perl -pi -e "s/styles\.css(\?v=[0-9a-f]+)?\"/styles.css?v=$v\"/" $(find site -name '*.html')
```

`_headers` sets the security headers and caching, and `_redirects` sends `/en` to `/`, `/zh-CN` and `/cn` to `/zh/`, `/zh-TW`, `/zh-HK` and `/tw` to `/zh-hant/`, `/jp` and `/ja-JP` to `/ja/`, and `/kr` and `/ko-KR` to `/ko/`. A new page needs its own lines in `_headers`.

## Languages

The home and privacy pages list all languages in four places: the `hreflang` links in its head (with `x-default` pointing at English), the `og:locale:alternate` tags (home pages), the header's language menu and the footer's language list. `sitemap.xml` lists every page with the same alternates. Adding a language means a new folder with both pages, an entry in each of those places on every page, its lines in `_headers`, and its screenshots, tour video and share image (the scripts above take the language list).

## Keeping it in step with the README

The facts on the site come from the READMEs (`README.md`, `README.zh-CN.md`, `README.zh-TW.md`, `README.ja.md`, `README.ko.md`), often sentence for sentence: supported agents, platforms and requirements, install steps, the folders TokenDot reads, the list of times it goes online, the comparison and the disclaimer. When the README changes any of these, change every page too.
