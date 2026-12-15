"""TokenDot motion graphics. Scene coordinates use a 1080 px short side."""

import json
from functools import lru_cache
from math import cos, pi, sin, sqrt
from pathlib import Path

import numpy as np
import skia as sk
from timing import (
    CACHE_MISSES,
    FAILURE_CLICK,
    INSIGHTS,
    LATENCY,
    OUTRO,
    QUALITY,
    SHORT_LATENCY,
    SHORT_OUTRO,
    SHORT_QUALITY,
    SHORT_SPEED,
    SHORT_UPLOAD,
    SPEED,
    TRACE,
    TRAY,
    UPLOAD,
    USAGE_CLICK,
)

ROOT = Path(__file__).resolve().parent
cn = sk.Canvas()  # The renderer binds its raster canvas for each composition.
PAPER, WHITE, INK, SOFT, MUTE, LINE, WELL = (
    "#faf9f5",
    "#ffffff",
    "#141413",
    "#54534e",
    "#77766e",
    "#deddd5",
    "#f0eee6",
)
CLAY, BLUE, ORANGE, GREEN, YELLOW, VIOLET = (
    "#c6613f",
    "#2a78d6",
    "#eb6834",
    "#1baf7a",
    "#eda100",
    "#6250d6",
)
PAL = (BLUE, ORANGE, GREEN, YELLOW, "#e87ba4", "#008300", VIOLET, "#e34948")
SAMPLE = sk.SamplingOptions(sk.FilterMode.kLinear)
CUBIC = sk.SamplingOptions(sk.CubicResampler.Mitchell())
XY, RR = sk.Rect.MakeXYWH, sk.RRect.MakeRectXY
CACHE = lru_cache(maxsize=None)
W, H, V, EN = 1920, 1080, False, False


def setup(vertical=False, english=False):
    global W, H, V, EN
    V, EN = vertical, english
    W, H = (1080, 1920) if V else (1920, 1080)


def L(zh, en):
    return en if EN else zh


def sat(v):
    return max(0.0, min(1.0, v))


def mix(a, b, t):
    return a + (b - a) * t


def inv(a, b, t):
    return sat((t - a) / (b - a))


def ease(x):
    return x * x * x * (x * (x * 6 - 15) + 10)


def e(t, a, b):
    return ease(inv(a, b, t))


def out(t, a, b):
    return 1 - (1 - inv(a, b, t)) ** 4


def gate(t, a, b, r=0.42):
    return e(t, a, a + r) * (1 - e(t, b - r, b))


@CACHE
def rgb(s):
    return int(s[1:], 16)


def color(s, a=1):
    return (int(sat(a) * 255 + 0.5) << 24) | rgb(s)


def fill(s, a=1, blur=0, width=0):
    p = sk.Paint(Color=color(s, a), AntiAlias=True)
    if width:
        p.setStyle(sk.Paint.kStroke_Style)
        p.setStrokeWidth(width)
        p.setStrokeCap(sk.Paint.kRound_Cap)
        p.setStrokeJoin(sk.Paint.kRound_Join)
    if blur:
        p.setMaskFilter(sk.MaskFilter.MakeBlur(sk.BlurStyle.kNormal_BlurStyle, blur))
    return p


def rect(x, y, w, h, r=0, c=INK, a=1, stroke=0, blur=0):
    if a > 0.001 and w > 0 and h > 0:
        cn.drawRoundRect(XY(x, y, w, h), r, r, fill(c, a, blur, stroke))


def ball(x, y, r, c=INK, a=1, stroke=0, blur=0):
    if a > 0.001 and r > 0:
        cn.drawCircle(x, y, r, fill(c, a, blur, stroke))


def line(x, y, u, v, c=INK, a=1, w=2):
    if a > 0.001:
        cn.drawLine(x, y, u, v, fill(c, a, 0, w))


def path(pts, c=INK, a=1, w=2, closed=False):
    if len(pts) < 2 or a <= 0.001:
        return
    p = sk.Path()
    p.addPoly(pts, closed)
    cn.drawPath(p, fill(c, a, 0, w))


def shadow(x, y, w, h, r=26, a=1, size=1, c=PAPER):
    rect(x + 7, y + 26 * size, w - 14, h - 12, r, "#392d1c", 0.128 * a, blur=31 * size)
    rect(x, y + 6 * size, w, h, r, "#392d1c", 0.057 * a, blur=6 * size)
    rect(x, y, w, h, r, c, a)
    rect(x, y, w, h, r, INK, 0.13 * a, 1.4)


def clip(x, y, w, h, r=0):
    cn.save()
    cn.clipRRect(RR(XY(x, y, w, h), r, r), True)


def push(x, y, z=1, rot=0, px=0, py=0):
    cn.save()
    cn.translate(x, y)
    if rot:
        cn.rotate(rot)
    cn.scale(z, z)
    cn.translate(-px, -py)


def pop():
    cn.restore()


def layer(a):
    if a >= 0.999:
        cn.save()
    else:
        cn.saveLayerAlpha(None, int(255 * sat(a)))


@CACHE
def font(family, weight, size):
    typ, style = {
        "cn": ("PingFang SC", ["Regular", "Medium", "Semibold", "Semibold"]),
        "latin": ("Helvetica Neue", ["Regular", "Medium", "Bold", "Bold"]),
        "mono": ("Menlo", ["Regular", "Regular", "Bold", "Bold"]),
    }[family]
    mgr = sk.FontMgr.RefDefault().matchFamily(typ)
    face = next(mgr.createTypeface(i) for i in range(mgr.count()) if mgr.getStyle(i)[1] == style[weight])
    f = sk.Font(face, size)
    f.setEdging(sk.Font.Edging.kAntiAlias)
    f.setSubpixel(True)
    f.setLinearMetrics(True)
    f.setHinting(sk.FontHinting.kNone)
    return f


@lru_cache(maxsize=1500)
def typeset(s, size, weight, kind, track):
    builder = sk.TextBlobBuilder()
    advance, prev = 0.0, ""
    rows = {}
    for ch in s:
        fam = "cn" if ord(ch) > 255 else kind
        f = font(fam, weight, size)
        glyph = f.unicharToGlyph(ord(ch))
        if not glyph:
            raise ValueError("Missing glyph " + ch)
        if prev:
            advance += size * (
                track
                if track is not None
                else (
                    -0.021 if fam == "cn" else 0 if kind == "mono" else -0.043 if size >= 60 else -0.018
                )
            )
            if prev + ch in ("To", "Te", "Ta", "Yo", "Ve", "Wa", "AV") and kind != "mono":
                advance -= 0.061 * size
        glyphs, offsets = rows.setdefault(fam, ([], []))
        glyphs.append(glyph)
        offsets.append(advance)
        advance += f.getWidths([glyph])[0]
        prev = ch
    for fam, (glyphs, offsets) in rows.items():
        builder.allocRunPosH(font(fam, weight, size), glyphs, offsets, 0.0)
    return builder.make(), advance


def tw(s, size, w=1, kind="latin", track=None):
    return typeset(str(s), size, w, kind, track)[1] if s != "" else 0


def text(s, x, y, size, w=1, c=INK, a=1, align="left", kind="latin", maxw=None, track=None):
    if a < 0.002 or s == "":
        return
    blob, width = typeset(str(s), size, w, kind, track)
    scale = min(1, maxw / width) if maxw and width else 1
    left = {"left": 0, "center": -0.5, "right": -1}[align] * width
    push(x, y, scale)
    cn.drawTextBlob(blob, left, size * 0.354, fill(c, a))
    pop()


def rise(s, x, y, size, t, start, dur=0.63, w=2, c=INK, a=1, align="left", maxw=None, dy=None):
    k = out(t, start, start + dur)
    if k > 0.001:
        text(
            s,
            x,
            y + (dy if dy is not None else size * 0.65) * (1 - k),
            size,
            w,
            c,
            a * min(k * 1.55, 1),
            align,
            maxw=maxw,
        )


def brand_mark(x, y, size, a=1):
    if a <= 0.001:
        return
    layer(a)
    rect(x - size / 2, y - size / 2, size, size, size * 0.22, INK)
    ball(x, y, size * 0.20, PAPER)
    pop()


def brand(x, y, size=41, a=1, align="left"):
    if align == "center":
        x -= (tw("TokenDot", size, 2) + size * 0.98) / 2
    brand_mark(x + size * 0.31, y, size * 0.62, a)
    text("TokenDot", x + size * 0.95, y, size, 2, a=a)


def sample(a):
    text(
        L("样例数据", "Sample data"),
        W - (72 if V else 82),
        H - (186 if V else 55),
        24,
        0,
        SOFT,
        0.84 * a,
        "right",
    )


@CACHE
def img(rel):
    return sk.Image.open(str(ROOT / rel))


def picture(rel, x, y, w, h=None, src=None, a=1):
    im = img(rel)
    if not src:
        src = (0, 0, im.width(), im.height())
    h = h or w / src[2] * src[3]
    cn.drawImageRect(im, XY(*src), XY(x, y, w, h), CUBIC, sk.Paint(Alphaf=sat(a), AntiAlias=True))


def shot(name):
    return "media/" + L("zh", "en") + "/" + name + ".webp"


@CACHE
def paper(w, h):
    yy, xx = np.ogrid[-1 : 1 : h * 1j, -1 : 1 : w * 1j]
    shade = (
        4.0
        - 5.7 * (xx * 0.65 + yy * 0.7) ** 2
        - 4 * yy
        - 3.6 * xx**2
        + np.random.default_rng(710).normal(0, 0.77, (h, w))
    )
    arr = np.empty((h, w, 4), dtype=np.uint8)
    for i, n in enumerate([249, 248, 243]):
        arr[:, :, i] = np.clip(shade + n, 0, 255)
    arr[:, :, 3] = 255
    return sk.Image.fromarray(arr, colorType=sk.ColorType.kRGBA_8888_ColorType)


def grid(x, y, w, h, a, step=36):
    if a <= 0.005:
        return
    pts = [(i, j) for i in range(int(x), int(x + w), step) for j in range(int(y), int(y + h), step)]
    cn.drawPoints(sk.Canvas.kPoints_PointMode, pts, fill("#6e665b", 0.18 * a, 0, 2.25))


def cross(x, y, a, r=8):
    line(x - r, y, x + r, y, SOFT, a, 1.6)
    line(x, y - r, x, y + r, SOFT, a, 1.6)


def pointer(x, y, t, click, a=1, size=1):
    if a <= 0.001:
        return
    hit = e(t, click - 0.12, click) - e(t, click, click + 0.17)
    prog = inv(click, click + 0.45, t)
    ball(x, y, 8 + 44 * out(prog, 0, 1), CLAY, (1 - prog) * 0.7 * a * (prog > 0), 3)
    push(x, y, size * (1 - 0.2 * hit), -12)
    arrow = [(0, 0), (0, 46), (11, 35), (17, 50), (26, 46), (19, 31), (35, 31)]
    p = sk.Path()
    p.addPoly(arrow, True)
    cn.save()
    cn.translate(1, 4)
    cn.drawPath(p, fill(INK, a * 0.2, 4))
    pop()
    path(arrow, WHITE, a, 6, True)
    path(arrow, INK, a, 0, True)
    pop()


@CACHE
def globe_data():
    rows = []
    for k, dy in enumerate(np.linspace(-0.992, 0.992, 45)):
        r = sqrt(1 - dy * dy)
        n = round(138 * r)
        for j in range(n):
            rows.append((dy, r, (j + (k % 2) * 0.5) * 2 * pi / n, k))
    return np.array(rows).T


def orb(t, x, y, R, scan, explode, opacity=1):
    if opacity <= 0.001:
        return
    dy, rr, angle, k = globe_data()
    phase = angle + t * 0.55 + dy * 1.2 + 0.13 * np.sin(dy * 7 + t * 2) + 0.45 * explode * dy
    u, v, z = rr * np.sin(phase), dy, rr * np.cos(phase)
    cs, sn = cos(0.29), sin(0.29)
    v, z = v * cs - z * sn, z * cs + v * sn
    tilt = 0.15 * sin(t * 1.1) - 0.18
    u, v = u * cos(tilt) - v * sin(tilt), v * cos(tilt) + u * sin(tilt)
    perspective = 4.5 / (4.5 - z)
    u0 = u * perspective
    dx = (u0 + 0.9) / 1.8
    cut = np.clip((scan - dx + 0.06) / 0.09, 0, 1)
    pulse = np.exp(-(((scan - dx) / 0.055) ** 2))
    x1 = x + R * (u0 * (1 + explode * 1.55) + np.sin(k * 2.3 + t * 2) * explode * 0.5)
    y1 = y + R * (
        v * perspective * (1 + explode * 0.72)
        + 0.052 * cut * np.cos(8 * u + 3 * t)
        + explode * np.sin(angle * 3 + t) * 0.64
    )
    ref = np.clip(0.55 * z - 0.45 * u - 0.62 * v, 0, 1)
    alpha = np.clip(0.085 + 1.5 * (z + 0.12), 0.075, 1) * opacity
    rad = R * (0.0177 + 0.0041 * ref) * perspective * (0.88 + 0.12 * z) * (1 + pulse * 0.32)
    other = np.select([v < -0.62, v < -0.18, v < 0.19, v < 0.54], [3, 2, 1, 0], default=0)
    burnt = (
        np.array([185, 73, 37])[None, :]
        + (ref**1.8)[:, None] * [59, 77, 73]
        - (1 - np.clip(z, 0, 1))[:, None] * [54, 36, 22]
    )
    colors = np.array([[37, 112, 204], [229, 96, 43], [16, 162, 111], [226, 154, 3]])[other]
    inside = colors * (0.82 + 0.29 * ref[:, None])
    col = burnt * (1 - cut[:, None]) + inside * cut[:, None]
    col = col * (1 - pulse[:, None] * 0.45) + pulse[:, None] * 0.45 * 255
    c = np.clip(col, 0, 255).astype(np.int64)
    if t > 1.69:
        # Aim at fixed pixels, keeping the colored wave continuous until it
        # resolves into the original 30-day usage plot.
        tx, ty, target, _ = chart_targets(L("zh", "en"))
        x2, y2, zoom = chart_pos(t)
        f = np.clip((t - 1.69 - 0.18 * (tx / 1576)) / 0.73, 0, 1)
        f = f**3 * (10 - 15 * f + 6 * f**2)
        x1 = mix(x1, x2 + tx * zoom, f)
        y1 = mix(y1, y2 + ty * zoom, f)
        rad = mix(rad, 3.53 * zoom, f)
        alpha = mix(alpha, 0.93 * opacity, f)
        c = mix(c, target, f[:, None]).astype(np.int64)

    ca = (np.rint(alpha * 255).astype(np.int64) << 24) + (c[:, 0] << 16) + (c[:, 1] << 8) + c[:, 2]
    p = sk.Paint(AntiAlias=True)
    visible = (x1 >= -rad) & (x1 < W + rad) & (y1 >= -rad) & (y1 < H + rad)
    indices = np.argsort(z)
    for i in indices[visible[indices]]:
        p.setColor(int(ca[i]))
        cn.drawCircle(float(x1[i]), float(y1[i]), float(rad[i]), p)


def reticle(x, y, r, a, t):
    if a <= 0.003:
        return
    for m in [-1, 1]:
        for n in [-1, 1]:
            cross(x + m * r, y + n * r, 0.67 * a, 10)
    ball(x, y, r * 1.065, SOFT, 0.19 * a, 1.2)
    push(x, y, 1, 8 * t)
    for i in range(120):
        phi = i * pi / 60.0
        l = 14 if i % 10 == 0 else 6 if i % 5 == 0 else 3
        r1 = r * 1.065
        line(
            cos(phi) * r1,
            sin(phi) * r1,
            cos(phi) * (r1 + l),
            sin(phi) * (r1 + l),
            INK,
            (0.52 if i % 10 == 0 else 0.27) * a,
            1.6,
        )
    pop()


# The UI normally shows the tree next to the inspector. Bring the failed
# span's inspector forward so the input and output are readable on a phone.
DATA = json.loads((ROOT / "media/trace.json").read_text())
TURN = DATA["turn"]
ROWS = TURN["trace"]
FAIL = next(i for i, s in enumerate(ROWS) if not s["ok"])
BAD = "#c2392f"
NEUTRAL = "#686761"
TRACK = "#e9e7e1"
ROW_COLORS = [VIOLET] + [BAD if not row["ok"] else BLUE if not row["kind"] else NEUTRAL for row in ROWS]


def elapsed(ms):
    if ms < 999.5:
        return f"{ms} " + L("毫秒", "ms")
    secs = f"{ms / 1000:.1f}" if ms < 10000 else str(round(ms / 1000))
    return secs + L(" 秒", " s")


def segment(i):
    if i == 0:
        return 0.0, 1.0
    row = ROWS[i - 1]
    return row["time"] / TURN["dur"], row["duration"] / TURN["dur"]


def trace_pos(t):
    lean = e(t, 3.16, 4.53)
    cx, cy = (540, 1142 - lean * 169) if V else (1358 + lean * 9, 528 - lean * 12)
    return cx, cy, (1.008 - 0.109 * lean if V else 0.988 + 0.024 * lean)


def trace_card(t):
    cx, cy, z = trace_pos(t)
    a = e(t, 1.05, 2.01)
    select = e(t, 3.29, 3.72)
    if a <= 0:
        return
    push(cx, cy, z, 0, 470, 391)
    layer(a)
    shadow(0, 0, 940, 782, 32, c=PAPER)
    # Title strip follows the session breadcrumb. The lanes use TraceView
    # start offsets and durations throughout, including the short final gap.
    text(TURN["project"], 43, 66, 35, 2)
    text(" / ", 238, 66, 34, 0, MUTE)
    text(L(f"第 {TURN['turn']} 回合", f"Turn {TURN['turn']}"), 283, 66, 35, 2)
    text(L(f"{len(ROWS)} 个 span", f"{len(ROWS)} spans"), 895, 66, 30, 1, SOFT, align="right")
    line(0, 128, 940, 128, LINE, 1, 2)
    labels = [L("回合", "Turn"), *(s["name"] for s in ROWS)]
    for i, label in enumerate(labels):
        yy = 183 + i * 89
        color = ROW_COLORS[i]
        chosen = i == FAIL + 1
        if chosen:
            rect(17, yy - 42, 905, 84, 10, INK, 0.066 * select)
            rect(17, yy - 42, 5, 84, 2, CLAY, select)
        if i:
            line(39, yy - 44, 898, yy - 44, LINE, 0.9, 1.4)
        p = out(t, 1.3 + i * 0.05, 1.84 + i * 0.05)
        ball(54, yy, 8, color, p)
        text(
            label,
            79,
            yy,
            30 if i == 1 else 34,
            2 if not i or chosen else 1,
            BAD if chosen else INK,
            p,
            kind="mono" if i else "latin",
            maxw=264,
        )
        tx, twid = 377, 369
        x0, s = segment(i)
        rect(tx, yy - 10, twid, 20, 10, TRACK, p)
        dur = TURN["dur"] if i == 0 else ROWS[i - 1]["duration"]
        width = max(8, twid * s)
        r = out(t, 1.42 + i * 0.066, 2.14 + i * 0.066)
        rect(tx + x0 * twid, yy - 10, width * r, 20, 10, color)
        text(
            elapsed(dur),
            892,
            yy,
            33,
            2 if chosen or not i else 1,
            BAD if chosen else INK,
            p,
            "right",
            maxw=122,
        )
        if chosen:
            fx = tx + (x0 + s * 0.5) * twid
            phase = inv(2.17, 3.32, t)
            if phase > 0:
                ball(fx, yy, 18 + 37 * phase, BAD, 0.70 * (1 - phase), 3)
    r = e(t, 2.52, 3.25)
    pointer(mix(823, 642, r), mix(698, 541, r), t, 3.31, gate(t, 2.51, 4.31, 0.28), 1.16)
    pop()
    pop()


# Coordinates are in the 2x sample chart. Sample its colored pixels once so
# the loose particles meet the actual stacks instead of an approximate curve.
@CACHE
def chart_targets(lang):
    pixels = img("media/" + lang + "/stats.webp").toarray(colorType=sk.ColorType.kRGBA_8888_ColorType)[
        :, :, :3
    ]
    centers = np.rint(135.8 + np.arange(30) * 47.59).astype(int)
    active = np.ptp(pixels[320:661, centers].astype(int), axis=2) > 58
    tops = np.argmax(active, axis=0) + 320
    heights = 661 - tops
    d, rr, angle, k = globe_data()
    # Freeze the order for the entire flight. Neighbours on the front of
    # the rotating shell become neighbours within each destination column.
    phase = angle + 1.83 * 0.55 + d * 1.2 + 0.13 * np.sin(d * 7 + 1.83 * 2)
    x = rr * np.sin(phase)
    y = d * cos(0.29) - rr * np.cos(phase) * sin(0.29)
    order = np.argsort(x + 0.07 * np.sin(phase * 3))
    ends = np.rint(np.r_[0, np.cumsum(heights)] * len(d) / heights.sum()).astype(int)
    tx = np.empty_like(d)
    ty = np.empty_like(d)
    col = np.empty((len(d), 3))
    blue_top = []
    for i, mid in enumerate(centers):
        ids = order[ends[i] : ends[i + 1]]
        ids = ids[np.argsort(y[ids])]
        on = np.where(active[:, i])[0] + 320
        ty[ids] = on[np.linspace(0, len(on) - 1, len(ids)).astype(int)]
        tx[ids] = mid + np.sin(k[ids] * 3.7 + angle[ids] * 139.7) * 13
        col[ids] = pixels[ty[ids].astype(int), mid]
        samples = pixels[on, mid].astype(int)
        blue_top.append(
            int(
                on[(samples[:, 2] - samples[:, 0] > 125) & (samples[:, 1] < 165) & (samples[:, 0] < 80)][
                    0
                ]
            )
        )
    return tx, ty, col, blue_top


def chart_pos(t):
    focus = e(t, 2.68, 3.36)
    zoom = (0.573 if V else 0.938) * (1 + 0.025 * focus)
    return (W - 1576 * zoom) / 2, (780 - 99 * focus if V else 218 - 56 * focus), zoom


def title_scan(t):
    x0 = 540 if V else 1432
    y0 = 1124 if V else 532
    tx, ty, al = (540, 376, "center") if V else (127, 474, "left")
    disappear = e(t, 1.40, 1.94)
    burst = e(t, 1.66, 2.48)
    a = 1 - disappear
    x = mix(x0, W / 2, burst)
    y = mix(y0, H * 0.48, burst)
    radius = (376 if V else 362) * (1 + 0.29 * (1 - out(t, -0.16, 0.85)) - 0.053 * e(t, 0.87, 1.96))
    scan = mix(-0.36, 1.35, e(t, 0.06, 1.66))
    grid(x - 460, y - 455, 940, 930, a * 0.87, 36)
    reticle(x, y, radius * 1.035, a, t * 1.75)
    push(x, y + radius * 1.12)
    cn.scale(1, 0.118)
    ball(0, 0, radius * 0.75, "#763d26", 0.24 * a, blur=radius * 0.26)
    pop()
    orb(t, x, y, radius, scan, burst, 1 - e(t, 2.36, 2.78))
    dx = x + radius * (scan * 1.8 - 0.9)
    b = gate(t, 0.32, 1.41, 0.2)
    if b:
        rect(dx - 4, y - radius * 1.12, 8, 2.24 * radius, 4, WHITE, b, blur=6)
        line(dx, y - radius * 1.12, dx, y + radius * 1.12, INK, b * 0.79, 2)
        for yi in [y - radius * 1.12, y + radius * 1.12]:
            ball(dx, yi, 6, INK, b)
    # The product is visible from the very first frame even in a muted feed.
    ty -= 69 * disappear
    brand(tx, ty - 162, 53, a, al)
    for i, s in enumerate([L("给 coding agents", "X-ray your"), L("拍张 X 光", "coding agents.")]):
        rise(
            s,
            tx,
            ty + i * 124,
            106 if V else 109,
            t,
            -0.20 + i * 0.094,
            0.54,
            2,
            INK,
            a,
            al,
            931 if V else 869,
        )


def model_origin():
    return (143, 1155) if V else (373, 925)


def usage(t):
    x, y, z = chart_pos(t)
    appear = e(t, 2.03, 2.62)
    leave = e(t, 3.92, 4.29)
    if not appear or leave >= 1:
        return
    layer(1 - leave)
    push(0, -47 * leave)
    if V:
        brand(540, 246, 45, appear, "center")
    heading(L("过去 30 天的 Token 用量", "Token usage over 30 days"), t, 2.18, 394 if V else 106, appear)
    grid(x - 63, y - 60, z * 1576 + 132, z * 734 + 112, appear * 0.77, 37)
    push(x, y, z)
    shadow(0, 0, 1576, 738, 24, appear, 1.02)
    clip(0, 0, 1576, 738, 24)
    picture(shot("stats"), 0, 0, 1576, src=(0, 0, 1576, 728), a=appear)
    # Let the dots settle before revealing the full-color chart.
    mask = 1 - e(t, 2.37, 2.79)
    if mask:
        rect(110, 348, 1441, 314, 0, "#fbf9f7", mask)
    selected = e(t, USAGE_CLICK - 0.05, USAGE_CLICK + 0.35)
    if selected:
        for i, top in enumerate(chart_targets(L("zh", "en"))[3]):
            rect(118 + 47.59 * i, 309, 36, top - 309, 0, PAPER, 0.68 * selected)
    pop()
    pop()
    # Bring just the selected model forward. Its blue mark continues onto
    # the matching request in the trace. No other metric competes with it.
    f = out(t, USAGE_CLICK - 0.04, USAGE_CLICK + 0.48)
    if f:
        width, height = (890, 282) if V else (1270, 164)
        cy = 1100 if V else 843
        left = (W - width) / 2
        push(left, cy + 69 * (1 - f))
        layer(f)
        shadow(0, 0, width, height, 23, c=WHITE)
        by = 55 if V else 82
        ball(48, by, 13, BLUE, 1 - e(t, 3.94, 4.05))
        text(TURN["model"], 80, by, 46 if V else 43, 2, maxw=606 if V else 428)
        if V:
            line(36, 109, width - 36, 109, LINE)
        for i, (label, val) in enumerate(
            [(L("用量占比", "Share"), "38.7%"), (L("Token 用量", "Tokens"), "2.79B")]
        ):
            xx = (49 + i * 426) if V else (587 + i * 346)
            if not V:
                line(xx - 62, 36, xx - 62, 128, LINE)
            text(label, xx, 156 if V else 48, 32, 1, SOFT)
            text(val, xx, 224 if V else 114, 66 if V else 62, 2)
        pop()
        pop()
    m = out(t, 2.46, USAGE_CLICK)
    pointer(
        x + z * mix(897, 327, m),
        y + z * mix(416, 135, m),
        t,
        USAGE_CLICK,
        gate(t, 2.47, 3.66, 0.19),
        1.05,
    )
    pop()
    pop()


def follow_model(t, speed_only=False):
    # A single bead links the usage selection to the request on the next shot.
    sx, sy = model_origin()
    cx, cy, z = trace_pos(2)
    tx, ty = cx - 416 * z, cy - 119 * z
    if speed_only:
        # Land at the start of the blue time-to-first-token meter.
        tx, ty = (222.5, 878) if V else (228.5, 750)

    def pos(elapsed):
        u = e(elapsed, 3.99, 4.81)
        return mix(sx, tx, u) + sin(pi * u) * (135 if V else -32), mix(sy, ty, u) - sin(pi * u) * (
            53 if V else 143
        )

    a = gate(t, 3.91, 4.97, 0.17)
    for i in range(14, 0, -1):
        ball(*pos(t - i * 0.011), 7 * (1 - i / 15), BLUE, (1 - i / 15) * gate(t, 4.03, 4.85, 0.22))
    radius = 10 + 24 * e(t, 3.94, 4.34) * (1 - e(t, 4.45, 4.85))
    ball(*pos(t), radius + 4, WHITE, a)
    ball(*pos(t), radius, BLUE, a)


def incident(t):
    leave = e(t, 7.36, 8.12)
    enter = e(t, 1.82, 2.21)
    if not enter:
        return
    layer(enter * (1 - leave))
    push(W / 2, H / 2 - leave * 127, 1 - 0.038 * leave + 0.018 * e(t, 4.31, 7.22), 0, W / 2, H / 2)
    cx, cy, z = trace_pos(t)
    x, y = (W / 2, 365) if V else (111, 455)
    al = "center" if V else "left"
    brand(x, 187 if V else 232, 51, 1, al)
    intro = 1 - e(t, 3.23, 3.67)
    if intro:
        rise(
            L("展开一个回合", "Inside one turn"),
            x,
            y - 55 * (1 - intro),
            71,
            t,
            1.81,
            0.43,
            2,
            INK,
            intro,
            al,
            789 if V else 745,
        )
        rise(
            elapsed(TURN["dur"]),
            x,
            y + (176 if V else 187) - 55 * (1 - intro),
            163 if V else 186,
            t,
            1.86,
            0.54,
            2,
            INK,
            intro,
            al,
            790 if V else 746,
        )
    grid(cx - 490, cy - 442, 980, 910, 0.78, 36)
    trace_card(t)

    if t > 3.42:
        if V:
            rise(
                L("第 2 次 Bash 调用失败", "The second Bash call failed"),
                540,
                336,
                77,
                t,
                3.59,
                0.56,
                2,
                INK,
                1,
                al,
                915,
            )
            rise(L("用时 4.2 秒", "4.2 seconds elapsed"), 540, 465, 62, t, 3.76, 0.63, 1, SOFT, 1, al)
        else:
            rise(
                L("第 2 次 Bash 调用", "The second Bash call"),
                x,
                362,
                65,
                t,
                3.58,
                0.57,
                2,
                INK,
                1,
                al,
                690,
            )
            rise(L("4.2 秒后失败", "failed after 4.2 s"), x, 479, 97, t, 3.74, 0.68, 2, INK, 1, al, 705)
        report = out(t, 3.68, 4.49)
        if report:
            layer(report)
            x0, y0 = (W / 2, 1489) if V else (464, 742)
            x1 = cx + 170 * z
            y1 = cy + (183 + (FAIL + 1) * 89 - 391) * z
            zoom = mix(0.26, 1.06 if V else 1.0, report)
            push(mix(x1, x0, report), mix(y1, y0, report) - 44 * sin(pi * report), zoom, 0, 360, 146)
            shadow(0, 0, 720, 292, 21, size=0.7, c=WHITE)
            text(L("执行命令", "Run command"), 38, 48, 27, 1, SOFT)
            ball(471, 48, 6, BAD)
            text("Exit code 1", 494, 48, 27, 2, BAD, kind="mono")
            text(DATA["test"]["input"], 37, 115, 36, 2, kind="mono", maxw=645)
            line(35, 158, 684, 158, LINE, 1, 1.5)
            text("query_test.go:214", 37, 194, 27, 1, SOFT, kind="mono")
            failure = DATA["test"]["output"].rsplit(": ", 1)[-1]
            show = out(t, 4.55, 5.22)
            rect(26, 223, tw(failure, 34, 2, "mono") * show + 20, 50, 7, BAD, 0.10 * show)
            text(failure, 37, 248, 34, 2, INK, 1, kind="mono", maxw=650)
            pop()
            pop()
        if not V:
            rise(
                L("测试预期返回 3 行，实际只有 2 行。", "The test expected three rows and got two."),
                x,
                969,
                38,
                t,
                4.81,
                0.58,
                1,
                SOFT,
                1,
                al,
                706,
            )
    pop()
    pop()


def heading(s, t, ts, y, a=1):
    rise(s, W / 2, y, 84 if V else 74, t, ts, 0.62, 2, INK, a, "center", 916 if V else W - 242)


def draw(t, teaser=False, upload_cut=False):
    if t < 4.31:
        usage(t)
    if t < 2.8:
        title_scan(t)
    if upload_cut:
        if SHORT_SPEED + 0.18 < t < SHORT_UPLOAD + 0.1:
            model_speed((t - SHORT_SPEED - 0.23) * 4 / 2.77)
        if 3.91 < t < 4.97:
            follow_model(t, speed_only=True)
        if SHORT_UPLOAD - 0.23 < t < SHORT_OUTRO + 0.12:
            upload_story(t - SHORT_UPLOAD)
    else:
        quality_start = SHORT_QUALITY if teaser else QUALITY
        latency_start = SHORT_LATENCY if teaser else LATENCY
        end = SHORT_OUTRO if teaser else SPEED
        if TRACE - 0.2 < t < quality_start + 0.15:
            # Both cuts give the viewer the same time to follow the
            # pointer. Shorten just the hold on the expanded test failure.
            offset = FAILURE_CLICK - 3.31
            hold = offset + 8 - quality_start
            incident(t - offset + hold * e(t, 6.62, quality_start - 0.34))
        if 3.91 < t < 4.97:
            follow_model(t)
        if quality_start - 0.31 < t < latency_start + 0.21:
            quality((t - quality_start) * 4 / (latency_start - quality_start))
        if abs(t - quality_start) < 1:
            follow_failure(t - quality_start)
        if latency_start - 0.33 < t < end + 0.22:
            latency((t - latency_start) * 4 / (end - latency_start))
    if teaser or upload_cut:
        sample(gate(t, 1.92, SHORT_OUTRO, 0.41))
        if t > SHORT_OUTRO - 0.12:
            outro(t - SHORT_OUTRO + 3, teaser=True)
        return
    if SPEED - 0.04 < t < UPLOAD + 0.15:
        model_speed((t - SPEED) * 4 / (UPLOAD - SPEED))
    if UPLOAD - 0.23 < t < CACHE_MISSES + 0.13:
        upload_story(t - UPLOAD)
    # Retain both the weekly finding and the supporting session.
    ct = (t - CACHE_MISSES) * 8 / (INSIGHTS - CACHE_MISSES) + 16
    if 15.76 < ct < 20.35:
        cache_stack(ct)
    if 19.76 < ct < 24:
        finding(ct)
    if INSIGHTS - 0.32 < t < TRAY + 0.12:
        insights(t - INSIGHTS)
    if TRAY - 0.20 < t < OUTRO + 0.19:
        tray(t - TRAY)
    if t < OUTRO:
        sample(gate(t, 1.92, OUTRO, 0.42))
    if t > OUTRO - 0.18:
        outro(t - OUTRO)


def plane(t, i, width, a):
    # Thin, translucent layers open like a stack of cache entries.
    theta = 0.58 + 0.084 * sin(t * 0.83)
    ct, st = cos(theta), sin(theta)

    def uv(x, y, z=0):
        u, v = ct * x + st * y, -st * x + ct * y
        return (u * width, v * width * 0.435 - z)

    shape = [
        (-0.47, -0.35),
        (0.47, -0.35),
        (0.5, -0.32),
        (0.5, 0.32),
        (0.47, 0.35),
        (-0.47, 0.35),
        (-0.5, 0.32),
        (-0.5, -0.32),
    ]
    path([uv(x, y, -10) for x, y in shape], "#766859", a * 0.23, 0, True)
    path([uv(x, y, -5) for x, y in shape], "#eee8de", a * 0.86, 0, True)
    path([uv(x, y, 0) for x, y in shape], "#fffefa", a * 0.9, 0, True)
    path([uv(x, y, 0) for x, y in shape], "#79736b", a * 0.55, 1.25, True)
    phase = inv(16.04 + i * 0.18, 17.4 + i * 0.18, t)
    for j in range(12):
        for l in range(17):
            u = (l - 8) / 19.5
            v = (j - 5.5) / 19.5
            x, y = uv(u, v, 1)
            on = (l * 3 + (j * 13 + i * 9) % 17) % 19 > 4
            burnt = j in (3, 4, 5, 8, 9) and (l + j * 3 + i) % 7 > 1
            c = CLAY if burnt else ("#282521" if on else "#c3bdb0")
            distant = 0.25 + 0.75 * (1 - st * u + ct * v)
            wave = 1 + 0.2 * sin(t * 4.0 + l * 0.5 - j * 0.6 + i * 0.85)
            push(x, y, 1)
            cn.scale(1, 0.56)
            ball(0, 0, 7.8 * wave, c, a * min(1.0, distant) * (0.9 if burnt else 0.63))
            pop()
    if phase > 0 and phase < 1:
        b = -0.45 + 0.90 * phase
        line(*uv(b, -0.329, 3), *uv(b, 0.329, 3), CLAY, a, 3)
    pt = uv(-0.49, 0.29, -3)
    ball(*pt, 6, CLAY, a)


def cache_stack(t):
    b = 1 - e(t, 19.52, 20.35)
    f = e(t, 15.85, 16.89)
    cx = 540 if V else 1368
    cy = 1162 if V else 542
    x = 540 if V else 128
    y = 219 if V else 306
    al = "center" if V else "left"
    disappear = e(t, 19.44, 19.96)
    grid(cx - 453, cy - 443, 924, 920, b * f, 35)
    push(cx, cy + (1 - f) * 185, (0.90 if V else 0.98) * (1 - 0.17 * disappear))
    push(0, 423)
    cn.scale(1, 0.16)
    ball(0, 0, 291, "#50301f", 0.23 * b * f, blur=95)
    pop()
    for i in range(6):
        k = out(t, 15.76 + 0.153 * i, 16.53 + 0.153 * i)
        if not k:
            continue
        push(
            110 * (1 - k) + 38 * sin(0.8 * t + i * 0.7) * (1 - disappear),
            (2.5 - i) * 106 * (1 - disappear) - 400 * (1 - k) + 7 * sin(t * 2.4 + i * 0.32),
            0.8 + 0.2 * k,
        )
        plane(t, i, 630, k * b)
        pop()
    pop()
    a = 1 - disappear
    y -= 66 * disappear
    rise(
        L("发现   /   过去 7 天", "Findings   /   Last 7 days"), x, y, 43, t, 16.06, 0.68, 1, SOFT, a, al
    )
    rise(
        L("空闲后，缓存重建了 6 次", "6 rebuilds after idle gaps"),
        x,
        y + (98 if V else 95),
        68,
        t,
        16.2,
        0.76,
        2,
        INK,
        a,
        al,
        872,
    )
    k = out(t, 16.64, 17.97)
    num = f"{2.1 * k:.1f}M"
    if k:
        text(
            num,
            x - (0 if V else 10),
            y + (279 if V else 313) + 40 * (1 - k),
            210 if V else 248,
            2,
            INK,
            a * min(k * 2, 1),
            al,
            track=-0.06,
        )
    rise(
        L("Token 没命中缓存", "tokens missed the cache"),
        x,
        y + (443 if V else 509),
        57,
        t,
        16.88,
        0.71,
        1,
        SOFT,
        a,
        al,
        763,
    )


def finding(t):
    intro1 = out(t, 19.72, 20.84)
    lift = e(t, 21.16, 21.82)
    exit1 = e(t, 23.39, 23.95)
    k = 1 - exit1
    a = e(t, 19.78, 20.09) * k
    if a < 0.001:
        return
    x = W / 2
    # The stack folds down into this sheet. Keep its type opaque as soon
    # as it covers the stack, even while the sheet is still growing.
    if t < 20.36:
        size = e(t, 19.76, 20.24)
        clip(
            W * (0.5 if V else 0.716) * (1 - size),
            H * (0.6 if V else 0.52) * (1 - size),
            W * size,
            H * size,
            37 * (1 - size),
        )
    grid(0, H * 0.28, W, H * 0.52, 0.85 * a, 37)
    layer(k)
    push(x, H / 2 - exit1 * 199, 1 - 0.045 * exit1, 0, x, H / 2)
    title = L("缓存失效后，模型要重读旧消息", "A cache miss can mean rereading old messages")
    heading(title, t, 20.05, 352 if V else 145, 1)
    if V:
        brand(x, 201, 41, 1, "center")
    # The README and website use different examples. Use the localized
    # desktop PNG for the English finding so its example title is English too.
    w = 924 if V else 1600
    h = w * L(259 / 1576, 261 / 1940)
    y = (744 if V else 451) - lift * (69 if V else 89) + 160 * (1 - intro1)
    z = (0.82 + 0.18 * intro1) * (1 + 0.025 * lift)
    push(x, y, z, (1 - intro1) * 2.4, w / 2, 0)
    shadow(-18, -68, w + 36, h + 94, 28, c=L("#fbf9f7", PAPER))
    ball(28, -24, 8, CLAY)
    text(L("发现", "Findings"), 49, -24, 31, 2)
    line(12, 6, w - 12, 6, LINE, 1, 1.4)
    if EN:
        picture("media/en/findings.png", 0, 16, w, h, (397, 232, 1940, 261))
    else:
        picture(shot("findings"), 0, 16, w, h, (0, 0, 1576, 259))
    y1 = h * L(0.655, 0.636) + 16
    x1 = w * L(0.014, 0.007)
    width = w * L(0.68, 0.73)
    rect(x1, y1, width, h * 0.32, 8, CLAY, lift * 0.92, 3)
    # Anchor the enlargement to the evidence row, not to the dollar estimate.
    cx = w * L(0.41, 0.375)
    pointer(
        mix(w * 0.81, cx, out(t, 20.44, 21.24)),
        mix(h * 0.59, y1 + h * 0.19, out(t, 20.44, 21.24)),
        t,
        21.23,
        gate(t, 20.44, 21.92, 0.28),
    )
    pop()
    if lift:
        line(x, y + h + 8, x, y + h + (156 if V else 117) * lift, SOFT, 0.53 * lift, 1.7)
        ball(x, y + h + 13, 6, CLAY, lift)
        width = 856 if V else 1436
        height = 338 if V else 190
        layer(lift)
        push(x, y + h + mix(12, 145 if V else 101, lift), 0.84 + 0.16 * lift, 0, width / 2, 0)
        shadow(0, 0, width, height, 28, c=WHITE)
        if V:
            text("design-system", 46, 60, 36, 1, SOFT)
            text("写数据迁移脚本 · 第 1 回合", 46, 131, 50, 2, maxw=774)
            line(46, 199, 807, 199, LINE)
            text("52 万 Token 没命中缓存", 46, 263, 55, 2, maxw=779)
        else:
            line(740, 36, 740, height - 36, LINE, 1, 2)
            text(L("design-system   /   第 1 回合", "billing   /   Turn 1"), 49, 52, 30, 1, SOFT)
            text(
                L("写数据迁移脚本", "Fix the out-of-range last page in the pagination API"),
                49,
                123,
                54,
                2,
                maxw=657,
            )
            text(L("没命中缓存", "Cache miss"), 801, 52, 30, 1, SOFT)
            text(L("52 万 Token", "520K tokens"), 801, 125, 68, 2)
        pop()
        pop()
    pop()
    pop()
    if t < 20.36:
        pop()


def dotwave(t, a, cy):
    # Softly flexing rows of dots behind the foreground artwork.
    if a < 0.002:
        return
    nx = 100 if not V else 60
    for j in range(25):
        pts = []
        for i in range(nx + 1):
            x = W * (i / nx)
            d = j / 24 - 0.5
            offset = sin(x * 0.004 + 1.41 * t + d * 2.3) * 117 + cos(x * 0.0061 + t * 1.28) * 36
            pts.append((x, cy + offset + d * (315 + 110 * sin(x * 0.007 - t * 1.5))))
        cn.drawPoints(sk.Canvas.kPoints_PointMode, pts, fill(CLAY, a * 0.47 * (1.0 - abs(d)), 0, 4.4))


def report_mark(x, y, phase):
    # The top binding stays fixed while the calendar ticks over to the follow-up.
    rect(x, y, 44, 41, 7, INK, 1, 2.9)
    line(x, y + 12, x + 44, y + 12, INK, 1, 2.6)
    for dx in (12, 32):
        line(x + dx, y - 5, x + dx, y + 5, INK, 1, 3.4)
    for i in range(7):
        ball(x + 9 + 8.6 * (i % 4), y + 21 + 9 * (i // 4), 2.4, INK, 1 - phase)
    path([(x + 13, y + 25), (x + 20, y + 32), (x + 31, y + 20)], CLAY, phase, 4)


def report_metric(t, w):
    # This is a percentage scale, not a count of sampled sessions. One dot
    # represents one percentage point of the 57% in the sample report.
    x, y = 66, 487
    show = e(t, 2.05, 2.38)
    recheck = out(t, 5.81, 6.52)
    rule = L("改了代码却没验证的会话占比", "Sessions with unchecked edits")
    action = L("下期复查", "Recheck next week")
    span = tw(action, 31, 2)
    text(rule, x, y, 36, 1, SOFT, show, maxw=w - 132 - span - 48)
    for i in range(100):
        col, row = divmod(i, 4)
        k = out(t, 2.06 + col * 0.009, 2.39 + col * 0.009)
        r = e(t, 2.17 + i * 0.009, 2.36 + i * 0.009) if i < 57 else 0
        px, py = x + 8 + col * (18 if V else 20), y + 64 + row * 20
        pulse = gate(t, 5.77 + col * 0.024, 6.38 + col * 0.024, 0.3)
        ball(px, py, (6.4 + pulse * 1.7) * k, LINE)
        if r:
            ball(px, py, 6.5 * r, CLAY)
    rise("57%", w - 65, y + 93, 117, t, 2.22, 0.45, 2, INK, align="right")
    if recheck:
        p = w - 64 - span
        rect(p - 12, y - 26, span + 24, 55, 9, CLAY, 0.12 * recheck)
        text(action, p, y, 31, 2, INK, recheck)


def report_overview(t, w, crop, focus):
    # Show the three highlights and suggestions, ending at the divider
    # above the autonomy metrics. The English highlight wraps to two lines.
    margin, y = 26, 148
    z = (w - 2 * margin) / crop[2]
    picture(shot("insights"), margin, y, w - 2 * margin, src=crop)
    u = out(t, 1.02, 1.48)
    if u:
        left = mix(margin + 18 * z, 0, focus)
        top = mix(y + 71 * z, 128, focus)
        width = mix(L(1080, 1540) * z, w, focus)
        height = mix(L(55, 94) * z, 568, focus)
        rect(left, top, width * u, height, 9, CLAY, 0.09 * u)
        rect(left, top, width * u, height, 9, CLAY, 0.88 * (1 - focus), 3)
        rect(left, top, width, height, 9, WHITE, e(t, 1.68, 1.92))


def report_detail(t, w, change):
    # The conclusion gives way to a suggestion. The same metric stays
    # visible because the next report will check it again.
    line(65, 423, w - 65, 423, LINE, e(t, 2.04, 2.32))
    clip(43, 132, w - 86, 285)
    if change < 1:
        push(0, -315 * change)
        rise(L("改完代码没做验证", "Skipping checks led to"), 63, 212, 57, t, 1.92, 0.45, maxw=w - 126)
        prefix = L("导致 ", "rework in ")
        main = prefix + L("2 次返工", "2 sessions.")
        rise(main, 62, 324, 89, t, 2.03, 0.5, maxw=w - 124)
        mark = out(t, 2.32, 2.96)
        scale = min(1, (w - 124) / tw(main, 89, 2))
        start = tw(prefix, 89, 2) * scale
        span = tw(main.rstrip("."), 89, 2) * scale - start
        rect(62 + start, 388, span * mark, 7, 3, CLAY)
        pop()
    if change:
        push(0, 315 * (1 - change))
        text(L("建议在 CLAUDE.md 里写明", "Add this rule to CLAUDE.md"), 65, 208, 45, 1, SOFT)
        instruction = L("改完代码，跑测试并报告结果", "Run tests and report the results.")
        text(instruction, 62, 319, 68, 2, maxw=w - 124)
        mark = out(t, 4.91, 5.57)
        rect(65, 386, min(tw(instruction, 68, 2), w - 126) * mark, 7, 3, CLAY)
        pop()
    pop()
    report_metric(t, w)


def report_sheet(t, w):
    opened = e(t, 0.74, 1.18)
    focus = e(t, 1.66, 2.14)
    change = e(t, 4.29, 4.82)
    crop = (0, 0, 1576, 528) if EN else (0, 0, 1158, 450)
    overview_h = 173 + (w - 52) * crop[3] / crop[2]
    h = mix(mix(134, overview_h, opened), 695, focus)
    push(0, (695 - h) * 0.5)
    for i in (2, 1):
        r = (1.85 + 0.57 * cos(1.24 * t + i)) * opened
        push(w / 2 + i * 6 * opened, h / 2 + i * 7 * opened, 1, i * r, w / 2, h / 2)
        shadow(0, 0, w, h, 28, size=0.5, c="#f8f6ef")
        pop()
    shadow(0, 0, w, h, 27, c=WHITE, size=0.87)
    report_mark(66, 46, change)
    text(L("洞察", "Insights"), 134, 66, 41, 2, a=1 - e(t, 1.67, 1.91))
    rise(L("质量意识", "Quality"), 134, 66, 39, t, 1.91, 0.43)
    rise(L("近 7 天", "Last 7 days"), w - 66, 67, 33, t, 1.02, 0.45, 1, SOFT, align="right")
    if t < 1.15:
        a = 1 - e(t, 0.78, 1.02)
        button = L("生成报告", "Generate report")
        span = tw(button, 36, 2) + 72
        x = w - 37 - span / 2
        press = gate(t, 0.58, 0.9, 0.15)
        push(x, 67, 1 - 0.06 * press)
        rect(-span / 2, -40, span, 80, 15, INK, a)
        text(button, 0, -1, 36, 2, WHITE, a, "center")
        pop()
        k = out(t, 0.11, 0.72)
        pointer(x + 42 - 227 * (1 - k), 92 + (1 - k) * 123, t, 0.73, gate(t, 0.07, 1.13, 0.32), 1.13)
    clip(0, 0, w, h, 27)
    if focus < 1 and h > 152:
        report_overview(t, w, crop, focus)
    if focus:
        report_detail(t, w, change)
    line(65, 128, w - 65, 128, LINE, opened)
    pop()
    pop()


def turn_page(t):
    # An opaque sheet separates the finding from the report.
    # Text on the two pages must never cross-fade into the same space.
    edge = mix(2020, -100, e(t, -0.32, 0.28))
    x, y = (0, edge) if V else (edge, 0)
    rect(x, y, W, H, 0, "#4e4439", 0.19, blur=25)
    clip(max(0, x), max(0, y), W, H)
    cn.drawImage(paper(W, H), 0, 0, SAMPLE)
    if V:
        line(0, y, W, y, LINE, 1, 2)
    else:
        line(x, 0, x, H, LINE, 1, 2)


def insights(t):
    if t < 0.28:
        turn_page(t)
    a = 1 - e(t, 7.78, 8.11)
    enter = out(t, -0.27, 0.71)
    leave = e(t, 7.54, 8.18)
    cx, cy = (540, 1125) if V else (1322, 530)
    layer(a)
    grid(cx - 563, cy - 452, 1128, 928, 0.87 * enter, 36)
    push(0, -112 * leave)
    x, y = (540, 316) if V else (126, 351)
    al = "center" if V else "left"
    title = L("洞察周报", "Weekly Insights")
    rise(title, x, y, 115 if not EN else 99, t, -0.15, 0.67, 2, INK, 1, al, 892 if V else 668)
    lines = [
        L("用自己的 Claude Code 或 Codex", "Your Claude Code or Codex CLI"),
        L("分析近 7 天的会话摘要", "reviews a week of session summaries."),
    ]
    for i, s in enumerate(lines):
        rise(
            s,
            x,
            y + 148 + i * 72,
            51 if V else 47,
            t,
            0.13 + 0.09 * i,
            0.65,
            1,
            INK,
            1,
            al,
            895 if V else 684,
        )
    rise(
        L(
            "默认关闭，生成报告时摘要会发给模型服务商",
            "Off by default. Reports send summaries to your provider.",
        ),
        x,
        y + 329,
        36,
        t,
        0.41,
        0.57,
        1,
        SOFT,
        1,
        al,
        873 if V else 697,
    )
    w = 864 if V else 910
    z = 1 + 0.022 * e(t, 1.64, 2.33) - 0.075 * leave
    push(cx, cy + (1 - enter) * 167, z, 3 * (1 - enter), w / 2, 348)
    report_sheet(t, w)
    pop()
    pop()
    pop()
    if t < 0.28:
        pop()


@CACHE
def agent_logo(agent):
    # Simple Icons (CC0), with the colors and view boxes from AgentLogo.tsx.
    name = agent.lower().replace(" ", "-")
    return sk.SVGDOM.MakeFromStream(sk.FILEStream(str(ROOT / "media" / "agents" / f"{name}.svg")))


def quota_panel(t, reset):
    # Match the compact 5h / 7d rows in PopoverPage, using only mock values.
    # The source badges are independent of each account's regular reset timers.
    data = [
        (
            "Codex",
            [(23, "2h 13m"), (59, "3d 20h")],
            L("全局重置：预告 14:11 前", "Global reset: By 14:11"),
        ),
        ("Claude Code", [(41, "3h 5m"), (18, "5d 2h")], ""),
        ("Gemini", [(0, "5h"), (25, "3d")], L("全局重置：预计 14:11", "Global reset: Expected 14:11")),
        ("Kimi Code", [(9, "5h"), (24, "7d")], ""),
    ]
    shadow(0, 0, 786, 904, 32, c=PAPER)
    text(L("额度", "Limits"), 37, 49, 30, 1, SOFT)
    text(L("已用", "Used"), 602, 49, 30, 1, SOFT, align="right")
    text(L("距重置", "Resets in"), 747, 49, 30, 1, SOFT, align="right")
    line(0, 91, 786, 91, LINE, 1, 1.8)
    for i, (agent, meters, msg) in enumerate(data):
        y = 133 + 181 * i
        fade = out(t, 0.07 + 0.085 * i, 0.69 + 0.085 * i)
        # The app uses a 13 px mark and a 6 px gap at a 13 px font size.
        size = 34
        push(37, y - size / 2, size / 24)
        layer(fade)
        agent_logo(agent).render(cn)
        pop()
        pop()
        text(agent, 37 + size * (1 + 6 / 13), y, size, 2, INK, fade)
        if msg:
            width = tw(msg, 28, 2)
            pos = 747 - width
            k = out(t, 2.93 + 0.23 * i, 3.57 + 0.23 * i)
            rect(pos - 14, y - 26, (width + 29) * k, 54, 9, CLAY, k * 0.088)
            rect(pos - 14, y - 26, (width + 29) * k, 54, 9, CLAY, k * 0.96, 2.55)
            text(msg, 747, y, 28, 2, INK, fade, "right")
            for j in range(0, int(width), 5):
                ball(pos + j, y + 20, 1.18, SOFT, fade)
        for j, (n, remaining) in enumerate(meters):
            r = out(t, 0.39 + i * 0.13 + j * 0.1, 1.6 + i * 0.13 + j * 0.1)
            yy = y + 56 + 53 * j
            text(("5h", "7d")[j], 37, yy, 30, 1, SOFT, fade)
            rect(98, yy - 6, 417, 12, 6, TRACK, fade)
            rect(98, yy - 6, 417 * n * 0.01 * r, 12, 6, SOFT, 0.99 - 0.30 * reset)
            text(str(n) + "%", 602, yy, 30, 2, INK, fade, "right")
            text(remaining, 747, yy, 29, 0, SOFT, fade, "right")
        if i < 3:
            line(37, y + 146, 747, y + 146, LINE, 0.83 * fade, 1.4)
    line(0, 833, 786, 833, LINE, 1, 1.8)
    text(L("全局重置来源", "Global reset data"), 37, 868, 23, 1, SOFT)
    text("codex-reset.com   /   NextReset", 747, 868, 24, 1, SOFT, align="right")
    pointer(
        689 - 35 * e(t, 3.36, 4.13),
        mix(152, 505, e(t, 3.36, 4.13)),
        t,
        9,
        gate(t, 2.69, 4.92, 0.35),
        1.04,
    )


def tray(t):
    f = out(t, -0.09, 0.91)
    reset = e(t, 2.56, 3.22)
    close = e(t, 5.54, 6.09)
    layer(e(t, -0.07, 0.36) * (1 - close))
    x = 540 if V else 536
    y = 1126 if V else 527
    grid(x - 485, y - 500, 992, 1004, 0.93, 34)
    push(
        x - (0 if V else close * 226),
        y + 143 * (1 - f) - close * 124,
        (0.95 + f * 0.044 + 0.021 * reset) * (1.128 if V else 1),
        -3.3 * (1 - f),
        393,
        452,
    )
    quota_panel(t, reset)
    pop()
    x, y, al = (540, 254, "center") if V else (1078, 293, "left")
    if V:
        brand(x, 154, 38, 1, al)
    if t < 2.89:
        a = 1 - e(t, 2.50, 2.89)
        rise(
            L("Claude Code 和 Codex", "Claude Code and Codex"),
            x,
            y + (44 if V else 60) - 62 * reset,
            73,
            t,
            0.11,
            0.67,
            2,
            INK,
            a,
            al,
            938 if V else 757,
        )
        rise(
            L("的额度就在菜单栏里", "limits in your menu bar"),
            x,
            y + (147 if V else 162) - 62 * reset,
            78,
            t,
            0.19,
            0.65,
            2,
            INK,
            a,
            al,
            906 if V else 741,
        )
        rise(
            L("查看 5 小时额度和周额度的重置时间", "See when your 5-hour and weekly limits reset."),
            x,
            y + (257 if V else 318) - 45 * reset,
            38,
            t,
            0.41,
            0.56,
            1,
            SOFT,
            a,
            al,
            877 if V else 740,
        )
    if reset:
        rise(
            L("Codex 和 Gemini", "Codex and Gemini"),
            x,
            y + (44 if V else 60),
            84,
            t,
            2.89,
            0.64,
            2,
            INK,
            1,
            al,
            909 if V else 739,
        )
        rise(
            L("全局重置提醒", "Global reset alerts"),
            x,
            y + (147 if V else 162),
            85,
            t,
            2.98,
            0.66,
            2,
            INK,
            1,
            al,
            911 if V else 738,
        )
        rise(
            L("提前重置的预告就在额度旁边", "Early reset notices appear beside your limits."),
            x,
            y + (257 if V else 318),
            39,
            t,
            3.13,
            0.55,
            1,
            SOFT,
            1,
            al,
            903 if V else 738,
        )
    pop()


def icon(x, y, sz, a=1):
    size = sz * 1.246
    rect(x - sz * 0.48, y - sz * 0.4, sz * 0.96, sz * 0.96, sz * 0.22, INK, 0.17 * a, blur=sz * 0.07)
    picture("media/app-source.png", x - size / 2, y - size / 2, size, a=a)


def outro(t, teaser=False):
    lock = out(t, 2.86, 3.74) if teaser else out(t, -0.021, 0.94)
    finish = e(t, 3.07, 4.38)
    x = W / 2
    yy = 756 if V else 384
    endy = 675 if V else 371
    # A first-party application icon sits inside a dot-matrix lock.
    ty = yy + 95 * (1 - lock)
    a = 0 if teaser else gate(t, 0.09, 3.98, 0.68)
    if a:
        dotwave(t, a * 0.26, yy + 31)
        agent_names(t, yy, a)
        layer(a)
        push(x, ty, 1 if not V else 1.16)
        reticle(0, 0, 290, 0.37 * a, t)
        # Stippled silhouette, cut out around the application icon.
        for i in range(22):
            p = out(t, -0.05 + i * 0.019, 0.54 + i * 0.019)
            for j in range(31):
                u, v = (j - 15) * 13, (i - 10.5) * 13
                if abs(u) > 156 and abs(v) > 98 and (abs(u) - 156) ** 2 + (abs(v) - 98) ** 2 > 42**2:
                    continue
                if (
                    abs(u) < 112
                    and abs(v) < 112
                    and (abs(u) < 74 or abs(v) < 74 or (abs(u) - 74) ** 2 + (abs(v) - 74) ** 2 < 43**2)
                ):
                    continue
                ball(u, v + 62 + (1 - p) * 103, 4.4 * p, INK, 0.93)
        latch = out(t, 0.35, 1.18)
        for j in range(4):
            radius = 93 + j * 13
            for m in range(30):
                rad = pi * m / 29.0
                ball(radius * cos(rad), -125 - radius * sin(rad) - 62 * (1 - latch), 4.2, INK)
            for m in range(1, 5):
                for side in (1, -1):
                    ball(side * radius, -125 + 13 * m - 62 * (1 - latch), 4.2, INK)
        pop()
        pop()
    # Translate the actual icon into the final wordmark instead of cutting
    # to an unrelated brand card.
    fs = 136 if V else 182
    logo_w = tw("TokenDot", fs, 2) + fs * 1.15
    endx = (W - logo_w) / 2 + fs * 0.46
    ix = mix(x, endx, finish)
    iy = mix(ty + 62 * (1.16 if V else 1.0), endy, finish) - sin(finish * pi) * 66
    icon(ix, iy, mix((211 if V else 184) * lock, fs * 0.92, finish), lock)
    b = 0 if teaser else 1 - e(t, 3.02, 3.68)
    y = (1193 if V else 761) - (1 - b) * 75
    rise(
        L("只读会话记录", "Read-only access to session logs"),
        x,
        y,
        86,
        t,
        0.33,
        0.67,
        2,
        INK,
        b,
        "center",
        902 if V else 1616,
    )
    if V:
        rise("统计在本机完成", x, y + 135, 49, t, 0.64, 0.65, 1, SOFT, b, "center")
        rise("无需 API Key", x, y + 211, 49, t, 0.77, 0.65, 1, SOFT, b, "center")
    else:
        rise(
            L(
                "统计在本机完成，无需 API Key",
                "Stats run on your machine. No API key needed.",
            ),
            x,
            y + 130,
            45,
            t,
            0.61,
            0.71,
            1,
            SOFT,
            b,
            "center",
            1680,
        )
    if t > 4.03:
        f = out(t, 4.03, 4.66)
        startx = ix + 0.69 * fs
        clip(startx - 5, endy - fs, fs * 5.3 * f + 0.01, fs * 2)
        text("TokenDot", startx - 125 * (1 - f), endy, fs, 2, INK, f)
        pop()
        rise(
            L("给 coding agents 拍张 X 光", "X-ray your coding agents."),
            x,
            endy + (208 if V else 195),
            66 if V else 62,
            t,
            4.26,
            0.69,
            1,
            INK,
            1,
            "center",
            918,
        )
        rise(
            "macOS    /    Windows    /    Linux",
            x,
            endy + (357 if V else 317),
            42 if V else 38,
            t,
            4.46,
            0.63,
            1,
            SOFT,
            1,
            "center",
        )

        rise(
            "tokendot.app",
            x,
            endy + (529 if V else 458),
            63 if V else 55,
            t,
            4.52,
            0.51,
            2,
            INK,
            1,
            "center",
        )
        k = out(t, 4.87, 5.61)
        rect(x - 57 * k, endy + (596 if V else 517), 114 * k, 6, 3, CLAY, k)


def quality(t):
    rise_in = out(t, -0.16, 0.76)
    close = e(t, 3.47, 4.16)
    opacity = e(t, -0.19, 0.24) * (1 - close)
    if opacity <= 0.001:
        return
    layer(opacity)
    push(W / 2, H / 2 - 128 * close, 1 + 0.025 * close, 0, W / 2, H / 2)
    w = 773 if V else 767
    rect_h = w * 881 / 776
    left = 540 if V else 1393
    center = 1147 if V else 516
    z = 1 + 0.042 * e(t, 1.19, 2.68)
    grid(left - 490, center - 482, 980, 964, 0.86, 35)
    push(
        left,
        center + 83 * (1 - rise_in),
        z * (0.91 + 0.09 * rise_in),
        -2.2 * (1 - rise_in),
        w / 2,
        rect_h / 2,
    )
    # The right half of the project's Quality view, including the two
    # different denominators for API errors and failed tool calls.
    shadow(-8, -10, w + 16, rect_h + 20, 24, c="#fbf9f7")
    clip(-8, -10, w + 16, rect_h + 20, 24)
    picture(shot("quality"), 0, 0, w, rect_h, (800, 0, 776, 881))
    scale = w / 776
    # Reveal the 30 days in a staggered sweep. The same scene singles
    # out Bash, then the API rate-limit group below.
    if t < 1.61:
        edge = mix(85, 752, e(t, -0.12, 1.36))
        rect(edge * scale, 256 * scale, (760 - edge) * scale, 242 * scale, 0, "#fbf9f7", 0.96)
    focus = gate(t, 1.0, 4.2, 0.3)
    for j, (y0, wait) in enumerate([(628, 1.06), (852, 1.98)]):
        if j:
            focus = gate(t, 1.89, 4.2, 0.38)
        k = out(t, wait, wait + 0.53)
        if k:
            rect(16 * scale, (y0 - 30) * scale, 741 * scale * k, 59 * scale, 6, CLAY, 0.07 * focus)
            rect(16 * scale, (y0 - 30) * scale, 741 * scale * k, 59 * scale, 6, CLAY, 0.94 * focus, 2.65)
    r = out(t, 0.44, 1.33)
    pointer(mix(491, 702, r) * scale, mix(385, 637, r) * scale, t, 1.32, gate(t, 0.54, 2.32, 0.26), 1.09)
    pop()
    pop()
    x0 = 540 if V else 117
    y0 = 227 if V else 237
    align = "center" if V else "left"
    rise(L("过去 30 天", "Last 30 days"), x0, y0, 43, t, 0.01, 0.5, 1, SOFT, align=align)
    for i, (num, label) in enumerate(
        [("0.6%", L("API 错误率", "API error rate")), ("2.8%", L("工具失败率", "Tool failure rate"))]
    ):
        xp = (315 if i == 0 else 751) if V else x0 + i * 389
        y = y0 + (125 if V else 172)
        rise(num, xp, y, 131 if V else 136, t, 0.09 + 0.115 * i, 0.6, 2, INK, 1, align, 392)
        rise(
            label,
            xp + 1,
            y + (124 if V else 129),
            46 if V else 45,
            t,
            0.21 + 0.115 * i,
            0.62,
            1,
            SOFT,
            1,
            align,
            350,
        )
    if not V:
        line(x0, 633, 830, 633, LINE, rise_in, 2)
        rise(L("从失败记录", "Open a failed call"), x0, 749, 67, t, 1.16, 0.66, 2, INK, 1, align, 736)
        rise(
            L("回到出错的会话", "to revisit its session."),
            x0,
            846,
            67,
            t,
            1.33,
            0.65,
            2,
            INK,
            1,
            align,
            749,
        )
    else:
        rise("从失败记录回到出错的会话", 540, 577, 54, t, 1.13, 0.5, 2, INK, 1, "center", 905)
    pop()
    pop()


def percentile_table(t, w, h):
    # Enlarge two rows from the span endpoint, one request group and one
    # named tool. Per-column bars make the tail visible within each row.
    cols = [("P50", "p50_ms"), ("P90", "p90_ms"), ("P99", "p99_ms")]
    head = 73 if V else 63
    col_w = 262 if V else 318
    start = 73 if V else 571
    rise_in = out(t, -0.05, 0.75)
    focus = e(t, 2.13, 2.76)
    z = -18 * (1 - focus)
    for j, (label, _) in enumerate(cols):
        x = start + col_w * j
        p = out(t, 0.04 + 0.16 * j, 0.78 + 0.16 * j)
        if j == 2:
            rect(x - 23, 24 + z, col_w - 6, h - 49, 14, BLUE, 0.069 * focus)
        text(label, x, head + 34 * (1 - p), 45 if V else 43, 2, INK if j == 2 else SOFT, p)
    line(40, head + 62, w - 40, head + 62, LINE, rise_in, 2)
    for i, (name, c) in enumerate([(TURN["model"], BLUE), ("Bash", NEUTRAL)]):
        row = next(r for r in DATA["groups"] if r["name"] == name)
        y = (212 + 328 * i) if V else (207 + 201 * i)
        p = out(t, 0.09 + i * 0.17, 0.71 + i * 0.17)
        ball(76, y + (0 if V else 22), 11, c, p)
        text(name, 106, y + (0 if V else 22), 40 if V else 42, 2, INK, p, maxw=411)
        if not V:
            text(
                L("模型请求", "Model request") if not i else L("工具调用", "Tool call"),
                106,
                y - 31,
                29,
                1,
                SOFT,
                p,
            )
        for j, (_, field) in enumerate(cols):
            x = start + j * col_w
            mark = 0.13 + i * 0.16 + j * 0.29
            k = out(t, mark, mark + 0.56)
            y1 = y + (108 if V else -3)
            text(elapsed(row[field]), x, y1 + 32 * (1 - k), 57 if V else 62, 2, INK, k, maxw=col_w - 49)
            f = e(t, mark, mark + 0.81)
            ww = col_w - (66 if V else 79)
            rect(x, y1 + 72, ww, 12, 6, TRACK, k)
            rect(x, y1 + 72, ww * f * row[field] / row["p99_ms"], 12, 6, c, k)
        if not i:
            line(43, y + (242 if V else 128), w - 43, y + (242 if V else 128), LINE, p, 1.7)
    if focus:
        x = start + col_w * 2
        rect(x, head + 37, (col_w - 72) * focus, 5, 2, INK)
        pointer(
            x + mix(188, 84, out(t, 1.56, 2.35)),
            mix(head + 228, head + 30, out(t, 1.56, 2.35)),
            t,
            2.35,
            gate(t, 1.57, 3.37, 0.37),
            1.15,
        )


def model_speed(t):
    f = out(t, -0.025, 0.73)
    leave = e(t, 3.49, 4.09)
    a = f * (1 - leave)
    if a < 0.002:
        return
    x = W / 2
    layer(a)
    push(x, H / 2 + 112 * (1 - f) - 116 * leave, 1 - 0.066 * leave, 0, x, H / 2)
    y = 265 if V else 159
    text(TURN["model"], x, y, 42, 1, SOFT, 1, "center", kind="mono", maxw=887)
    heading(L("把等待和生成分开看", "Time to first token and generation speed"), t, 0.02, y + 119)
    data = DATA["groups"][0]
    # Dots here are a visual rhythm, not individual token counts. The two
    # readings are independent medians over the available timing samples.
    for i in range(2):
        xc = W / 2 if V else (546 if i == 0 else 1372)
        yy = 660 + i * 525 if V else 532
        size = 172 if V else 158
        label = [
            L("首 Token P50", "Time to first token · P50"),
            L("生成速度中位数", "Median generation speed"),
        ][i]
        p = out(t, 0.1 + 0.25 * i, 0.74 + 0.25 * i)
        text(label, xc, yy - 106 + 48 * (1 - p), 45, 1, SOFT, p, "center")
        value = elapsed(data["ttft_p50_ms"]) if not i else str(round(data["gen_tps"]))
        unit = "" if not i else L("Token/秒", "tokens/s")
        left = xc - (tw(value, size, 2) + (tw(unit, 56, 1) + 23 if i else 0)) / 2
        text(value, left, yy + 39 + 66 * (1 - p), size, 2, INK, p)
        text(unit, left + tw(value, size, 2) + 23, yy + 73 + 66 * (1 - p), 56, 1, INK, p)
        width = 635
        for j in range(39):
            r = e(t, 0.24 + 0.029 * j + i * 0.39, 0.53 + 0.029 * j + i * 0.39)
            dx = xc - width / 2 + j * width / 38
            b = yy + 218
            if i == 0:
                ball(dx, b, 5.6, TRACK)
                ball(dx, b, 5.6 * r, BLUE)
                if j == 38:
                    ball(dx, b, 16 * r, BLUE, 0.28, 3)
            else:
                hh = 25 + 65 * (0.5 + 0.5 * sin(t * 5.22 - j * 0.71)) * (
                    0.35 + 0.65 * sin(j * 0.94 + t * 1.9) ** 2
                )
                rect(dx - 4, b - hh * r / 2, 8, hh * r, 4, GREEN, 0.95)
    if not V:
        line(x, 431, x, 828, LINE, e(t, 0.13, 0.59), 2)
    rise(
        L("过去 30 天，有计时记录的请求", "Last 30 days · requests with timing data"),
        x,
        1610 if V else 932,
        36,
        t,
        0.56,
        0.6,
        1,
        SOFT,
        1,
        "center",
        902 if V else 1345,
    )
    pop()
    pop()


def latency(t):
    enter = out(t, -0.22, 0.73)
    change = e(t, 3.55, 4.17)
    if enter and change < 1:
        layer(e(t, -0.19, 0.32) * (1 - change))
        push(W / 2, H / 2 - 183 * change, 1 + 0.069 * change, 0, W / 2, H / 2)
        x = W / 2
        y = 318 if V else 143
        heading(L("模型请求和工具调用的耗时", "Latency by model and tool"), t, -0.06, y)
        w, h = (899, 802) if V else (1558, 532)
        cy = (949 if V else 534) + 119 * (1 - enter)
        grid(x - w / 2 - 56, cy - h / 2 - 58, w + 121, h + 130, 0.84, 36)
        push(x, cy, 0.928 + enter * 0.072, -1.5 * (1 - enter), w / 2, h / 2)
        shadow(0, 0, w, h, 28, c=WHITE)
        percentile_table(t, w, h)
        pop()
        rise(
            L(
                "这次 Bash 用了 4.2 秒，超过近 30 天的 P99",
                "At 4.2 s, this Bash call exceeded the 30-day P99.",
            ),
            x,
            1519 if V else 927,
            52 if V else 48,
            t,
            1.61,
            0.68,
            1,
            SOFT,
            1,
            "center",
            926 if V else 1600,
        )
        pop()
        pop()


def agent_names(t, y, opacity):
    # Distinguish supported session formats from the four quota sources.
    names = ["Claude Code", "Codex", "Antigravity", "Kimi Code", "OpenCode", "DeepSeek Harness"]
    a = opacity * (1 - e(t, 2.93, 3.33))
    for i, name in enumerate(names):
        side = -1 if i < 3 else 1
        row = i % 3
        if V:
            yy = 202 + row * 66
            xx = 540 + side * 44
        else:
            yy = y + 12 + (row - 1) * 139
            xx = W / 2 + side * (503 - 22 * abs(row - 1))
        f = out(t, 0.19 + row * 0.098, 0.85 + row * 0.098)
        text(
            name,
            xx + side * 43 * (1 - f),
            yy,
            42 if V else 40,
            1,
            SOFT,
            a * f,
            "right" if side < 0 else "left",
        )
        if V:
            ball(540, yy, 5, CLAY, a * f)
        else:
            start = xx - side * 30
            end = W / 2 + side * (350 - 25 * abs(row - 1))
            line(start, yy, mix(start, end, f), yy, MUTE, 0.43 * a, 1.8)
            ball(mix(start, end, e(t, 0.24 + 0.2 * row, 1.12 + 0.2 * row)), yy, 5.8, CLAY, a * f)


def follow_failure(t):
    """Carry the failed span's marker onto the Bash group in the error list."""
    cx, cy, z = trace_pos(7.3)
    x0, y0 = cx + 168 * z, cy + 148 * z
    x1, y1 = (186, 1334) if V else (1042, 701)

    def position(p):
        u = e(p, -0.73, 0.69)
        return mix(x0, x1, u), mix(y0, y1, u) - (225 if V else 186) * sin(pi * u)

    a = gate(t, -0.87, 0.98, 0.27)
    trail = gate(t, -0.63, 0.75, 0.35)
    for j in range(28, 0, -1):
        ball(*position(t - j * 0.011), 10 * (1 - j / 32), BAD, trail * (1 - j / 29) ** 2 * 0.84)
    x, y = position(t)
    radius = 9 + 23 * e(t, -0.71, -0.12) * (1 - e(t, 0.12, 0.7))
    ball(x, y, radius + 4, WHITE, a)
    ball(x, y, radius, BAD, a)
    k = inv(0.48, 0.965, t)
    if k:
        ball(x, y, 13 + 48 * k, BAD, (1 - k) * 0.66, 2.4)


def wait_lanes(t):
    """Compare waits at the same model and reasoning effort, on cache hits."""
    text(L("首 Token 等待时间", "Time to first token"), 48, 58, 41, 2)
    cfg = L("同一模型、同一思考强度，均命中缓存", "Same model and effort, both cache hits")
    text(cfg, 48, 126, 29, 1, SOFT, maxw=785)
    line(0, 181, 884, 181, LINE, 1, 1.6)
    wait_start = 0.45
    waiting = inv(wait_start, 1.92, t)
    for j, (label, limit, multiple) in enumerate(
        [
            (L("小请求", "Small request"), "< 0.5 MB", 1),
            (L("大请求", "Large request"), "≥ 2 MB", 3.5),
        ]
    ):
        y = 247 + j * 181
        text(label, 48, y, 35, 2)
        text(limit, 48 + tw(label, 35, 2) + 24, y, 28, 1, SOFT)
        text(f"{multiple}×", 834, y, 43, 2, INK, out(t, 0.58 + 0.42 * j, 1.15 + 0.51 * j), "right")
        y += 71
        dist = 152 * multiple
        rect(49, y - 7, 782, 14, 7, TRACK)
        width = min(dist, 532 * waiting)
        rect(49, y - 9, width, 18, 9, BLUE)
        ball(49 + width, y, 12, BLUE)
        at = wait_start + (1.92 - wait_start) * multiple / 3.5
        if t > at:
            u = inv(at, at + 0.35, t)
            ball(49 + dist, y, 16 + 23 * u, BLUE, 0.63 * (1 - u), 2.8)
            for i in range(19):
                k = out(t, at + 0.019 * i, at + 0.31 + 0.019 * i)
                v = (0.52 + 0.48 * cos(t * 6.8 - i * 0.87)) * (0.52 + 0.48 * sin(i * 0.6) ** 2)
                h = (19 + 61 * v) * k
                rect(49 + dist + 24 + i * 11, y - h / 2, 6.6, h, 3.3, GREEN)
    line(0, 585, 884, 585, LINE, 1, 1.6)
    for x, c, label in [
        (49, BLUE, L("等待首 Token", "Waiting for first token")),
        (458, GREEN, L("生成速度正常", "Normal generation speed")),
    ]:
        ball(x + 7, 646, 8.8, c)
        text(label, x + 32, 646, 32, 1, INK, maxw=364)


def upload_plot(t):
    """A localized redraw of the upload panel. Keep the gaps in its series."""
    text(L("上传耗时", "Upload time"), 45, 54, 38, 2)
    label = L("每 MB 多等", "Extra wait per MB")
    text(label, 46, 128, 28, 1, SOFT)
    text(L("1.2 秒", "1.2 s"), 45, 189, 53, 2)
    text(L("约 6.8 Mbps", "~6.8 Mbps"), 208, 198, 29, 1, SOFT)
    text("P25–P75", 490, 128, 27, 1, SOFT)
    text(L("0.34 秒 – 1.7 秒", "0.34 s – 1.7 s"), 489, 188, 40, 2, maxw=354)
    line(0, 249, 884, 249, LINE, 1, 1.5)
    ball(57, 308, 10, YELLOW)
    verdict = L(
        "生成速度正常，上传可能拖慢了首 Token",
        "Generation is normal. Uploads may delay the first token.",
    )
    text(verdict, 84, 308, 32, 2, INK, maxw=754)
    # Schematic points follow the shape of the case. The selected value
    # and the summary are presented at the precision shown by the product.
    points = (0.40, None, 1.30, 1.48, 0.06, 1.18, 1.25, 1.05, None, 0.19, 2.7, 0.94, None, None, 0.80)
    base = 590
    for value in (0, 1, 2, 3):
        yy = base - value * 71
        line(108, yy, 835, yy, LINE if value else "#aaa99d", 1, 1.7)
        text(str(value) + L(" 秒", " s"), 86, yy, 25, 0, SOFT, align="right")

    def pt(j):
        return (136 + j * 47.7, base - (points[j] or 0) * 71)

    p = e(t, 3.35, 4.99)
    right = 110 + 730 * p
    clip(106, 350, max(1, right - 105), 251)
    for j, v in enumerate(points):
        if v is None:
            continue
        if j and points[j - 1] is not None:
            line(*pt(j - 1), *pt(j), BLUE, 1, 4)
        elif j == len(points) - 1 or points[j + 1] is None:
            ball(*pt(j), 6.5, BLUE)
    pop()
    text(L("每 MB 多等的时间", "Extra wait per MB"), 107, 648, 27, 1, SOFT)
    text(L("按天", "Daily"), 834, 648, 27, 1, SOFT, align="right")
    x, y = pt(10)
    active = gate(t, 4.97, 7.27, 0.26)
    if active:
        line(x, 359, x, base, SOFT, active, 2)
        ball(x, y, 18, BLUE, 0.17 * active)
        ball(x, y, 8.8, BLUE, active)
        layer(active)
        push(x - 32, y + 6 + 22 * (1 - active), 1, 0, 330, 0)
        shadow(0, 0, 330, 125, 14, size=0.41, c=WHITE)
        text(L("每 MB 多等", "Extra wait per MB"), 22, 32, 24, 1, SOFT)
        text(L("2.7 秒", "2.7 s"), 22, 85, 38, 2)
        text(L("约 2.9 Mbps", "~2.9 Mbps"), 308, 89, 25, 1, SOFT, align="right")
        pop()
        pop()
    k = e(t, 4.17, 5.02)
    pointer(mix(829, x + 2, k), mix(560, y + 6, k), t, 12, gate(t, 4.2, 6.02, 0.35), 1)


def upload_story(t):
    # The signal, per-MB estimate and suggestion each get a reading beat.
    # The two states of the upload panel move together in a single frame.
    show = e(t, -0.16, 0.29)
    leave = e(t, 8.47, 9.08)
    opacity = show * (1 - leave)
    if opacity <= 0.001:
        return
    x, y, align = (540, 221, "center") if V else (110, 251, "left")
    w = 929 if V else 729
    cx, cy = (540, 1154) if V else (1356, 528)
    layer(opacity)
    push(0, -135 * leave)
    grid(cx - 495, cy - 444, 994, 898, 0.78, 36)
    change = e(t, 2.97, 3.66)
    zoom = 1.018 + 0.040 * change + 0.021 * e(t, 4.35, 5.32)
    push(cx, cy + 99 * (1 - show), zoom, 0, 442, 353)
    shadow(0, 0, 884, 706, 25, c=PAPER)
    clip(0, 0, 884, 706, 25)
    if change < 1:
        push(0, -706 * change)
        wait_lanes(t)
        pop()
    if change:
        push(0, 706 * (1 - change))
        rect(0, 0, 884, 706, 0, PAPER)
        upload_plot(t)
        pop()
    pop()
    pop()

    start = 1 - e(t, 2.86, 3.27)
    if start:
        y0 = y - 76 * (1 - start)
        rise(
            L("Claude Code  /  首 Token", "Claude Code  /  Time to first token"),
            x,
            y0,
            39,
            t,
            -0.02,
            0.55,
            1,
            SOFT,
            start,
            align,
            w,
        )
        rise(
            L("大请求的等待时间", "Large requests took"),
            x,
            y0 + (98 if V else 132),
            74,
            t,
            0.06,
            0.55,
            2,
            INK,
            start,
            align,
            w,
        )
        rise(
            L("是小请求的", ""), x, y0 + (188 if V else 234), 72, t, 0.16, 0.56, 2, INK, start, align, w
        )
        rise(
            L("3.5 倍", "3.5×"),
            x,
            y0 + (349 if V else 438) if not EN else y0 + 305,
            175 if V else 192,
            t,
            0.56,
            0.78,
            2,
            INK,
            start,
            align,
            w,
        )
        if EN:
            rise("as long as small requests.", x, y0 + 466, 58, t, 0.71, 0.55, 2, INK, start, align, w)
    second = 1 - e(t, 5.38, 5.77)
    if t > 3.22 and second:
        y0 = y - 63 * (1 - second)
        rise(
            L("Claude Code  /  上传耗时", "Claude Code  /  Upload time"),
            x,
            y0,
            39,
            t,
            3.24,
            0.45,
            1,
            SOFT,
            second,
            align,
            w,
        )
        rise(
            L("每多上传 1 MB", "Each extra MB added"),
            x,
            y0 + (100 if V else 132),
            78,
            t,
            3.28,
            0.53,
            2,
            INK,
            second,
            align,
            w,
        )
        rise(
            L("首 Token 约多等", ""),
            x,
            y0 + (192 if V else 234),
            71,
            t,
            3.37,
            0.55,
            2,
            INK,
            second,
            align,
            w,
        )
        rise(
            L("1.2 秒", "~1.2 s"),
            x,
            y0 + (349 if V else 438) if not EN else y0 + 307,
            175 if V else 192,
            t,
            3.53,
            0.61,
            2,
            INK,
            second,
            align,
            w,
        )
        if EN:
            rise("to the first-token wait.", x, y0 + 460, 56, t, 3.66, 0.54, 2, INK, second, align, w)
    if t > 5.7:
        label = L("TokenDot 的建议", "TokenDot’s suggestion")
        lx = x - (tw(label, 40, 1) + 35) / 2 if V else x
        brand_mark(lx + 11, y, 22, e(t, 5.73, 6.02))
        rise(label, lx + 35, y, 40, t, 5.75, 0.4, 1, SOFT)
        rise(
            L("可能慢在上传", "Uploads may be slow"),
            x,
            y + (127 if V else 148),
            97,
            t,
            5.81,
            0.57,
            2,
            INK,
            1,
            align,
            w,
        )
        for i, s in enumerate(
            [
                L("换个网络重试，", "Try another network"),
                L("或检查代理出口。", "or check your proxy’s uplink."),
            ]
        ):
            rise(
                s,
                x,
                y + (262 if V else 305) + i * 84,
                62 if V else 57,
                t,
                6.09 + 0.13 * i,
                0.54,
                1,
                INK,
                1,
                align,
                w,
            )
    pop()
    pop()
