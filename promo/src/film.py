"""TokenDot motion graphics. Scene coordinates use a 1080 px short side."""

from functools import lru_cache
from math import cos, pi, sin, sqrt
from pathlib import Path

import numpy as np
import skia as sk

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
DURATION = 40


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


def brand(x, y, size=41, a=1, align="left"):
    if align == "center":
        x -= (tw("TokenDot", size, 2) + size * 0.98) / 2
    ball(x + size * 0.31, y, size * 0.31, CLAY, a)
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


# The scan plane recolors a rotating shell; each bead then travels to the
# matching data band in one of thirty columns on the usage page.
BAR_TOTAL = np.array(
    [
        76,
        71,
        351,
        240,
        305,
        195,
        249,
        110,
        131,
        328,
        363,
        370,
        323,
        191,
        119,
        66,
        200,
        326,
        365,
        349,
        424,
        100,
        116,
        376,
        302,
        408,
        340,
        314,
        69,
        44,
    ]
)
MODELS = [
    "claude-opus-5-5",
    "claude-fable-5-2",
    "gpt-6.1-sol",
    "claude-haiku-5-5",
    "claude-sonnet-5",
    "gpt-6.1-mini",
    "gpt-6.2-preview",
]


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
    if t > 3.66:
        f = np.clip((t - 3.66 - dx * 0.16) / 0.86, 0, 1)
        f = f * f * f * (10 - 15 * f + 6 * f * f)
        order = np.argsort(u0 + 0.34 * np.sin(phase * 3))
        cols = np.empty_like(order)
        cols[order] = np.repeat(
            np.arange(30),
            np.diff(np.rint(np.r_[0, np.cumsum(BAR_TOTAL)] * len(z) / BAR_TOTAL.sum()).astype(int)),
        )
        x2, y2, zoom = chart_pos(4.8)
        tx = x2 + (135.8 + cols * 47.59 + np.sin(angle * 573) * 11) * zoom
        ty = y2 + (659 - (0.5 - 0.488 * v) * BAR_TOTAL[cols] * 0.725) * zoom
        x1 += (tx - x1) * f
        y1 += (ty - y1) * f
        rad = rad * (1 - f) + zoom * 3.4 * f
        alpha = mix(alpha, 0.93 * opacity, f)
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


def intro(t):
    a = 1 - e(t, 3.18, 3.72)
    z = 1 + 1.64 * (1 - out(t, -0.095, 1.36)) - 0.056 * e(t, 1.22, 3.62)
    x = mix(W * 0.5, W * 0.747 if not V else W * 0.5, out(t, -0.04, 1.28))
    y = mix(H * 0.50, 535 if not V else 1125, out(t, 0, 1.33))
    r = (366 if not V else 387) * z
    q = e(t, 3.49, 4.48)
    x = mix(x, W * 0.5, q)
    y = mix(y, H * 0.47, q)
    s = mix(-0.33, 1.35, e(t, 1.35, 3.43))
    if V:
        tx, ty, sz, al = 540, 370, 108, "center"
    else:
        tx, ty, sz, al = 129, 471, 113, "left"
    grid(x - 480, y - 450, 960, 900, a * e(t, 0.49, 1.25), 36)
    push(x, y + r * 1.12)
    cn.scale(1, 0.125)
    ball(0, 0, r * 0.75, "#763d26", 0.26 * a, blur=r * 0.25)
    pop()
    reticle(x, y, r * 1.047, a * e(t, 0.38, 1.48), t)
    orb(t, x, y, r, s, q, 1 - e(t, 4.44, 4.87))
    dx = x + r * (s * 1.8 - 0.9)
    b = gate(t, 1.7, 3.07, 0.36)
    if b > 0:
        rect(dx - 4, y - r * 1.11, 8, r * 2.22, 4, WHITE, b, blur=6)
        line(dx, y - r * 1.11, dx, y + r * 1.11, INK, 0.76 * b, 1.8)
        for yi in [y - r * 1.11, y + r * 1.11]:
            ball(dx, yi, 6, INK, b)
    ty -= e(t, 3.18, 4.03) * 85
    brand(tx, ty - 158 + 26 * (1 - out(t, 0.23, 0.84)), 52, e(t, 0.19, 0.68) * a, al)
    headline = [L("给 coding agents", "X-ray your"), L("拍张 X 光", "coding agents.")]
    for i, row in enumerate(headline):
        rise(
            row,
            tx,
            ty + i * sz * 1.17,
            sz,
            t,
            0.673 + 0.119 * i,
            0.63,
            a=a,
            align=al,
            maxw=945 if V else 885,
        )
    rise(
        "Claude Code   /   Codex   /   Antigravity   /   Kimi Code",
        tx,
        ty + sz * 2.43,
        32,
        t,
        0.95,
        0.66,
        1,
        SOFT,
        a,
        al,
        915,
    )


def chart_pos(t):
    reveal = e(t, 5.24, 6.19)
    z = (0.57 if V else 0.935) * (1 + 0.031 * reveal)
    return (W - z * 1576) / 2, (791 - 97 * reveal if V else 234 - 60 * reveal), z


def heading(s, t, ts, y, a=1):
    rise(s, W / 2, y, 84 if V else 74, t, ts, 0.62, 2, INK, a, "center", 916 if V else W - 242)


def readout(t, x, y, label, value, k, a, maxw):
    # Names, values and order come from the sample summaries.
    v = out(t, k, k + 0.53)
    rise(label, x, y, 33 if V else 28, t, k, 0.5, 1, SOFT, a, "left", maxw)
    text(value, x, y + (80 if V else 65) + 40 * (1 - v), 74 if V else 61, 2, INK, a * v, maxw=maxw)


def stats(t):
    speed = e(t, 7.68, 8.16)
    exit1 = e(t, 11.23, 12.05)
    x, y, z = chart_pos(t)
    h = 723 - speed * 58
    v = e(t, 5.24, 6.19)
    a = e(t, 4.21, 4.86) * (1 - exit1)
    zoom = 1 + exit1 * 0.127 + 0.011 * e(t, 6.22, 7.76)
    if V:
        yy = 412 - 38 * v
    else:
        yy = 131 - 34 * v
    layer(1 - exit1)
    push(W * 0.5, H * 0.51 + exit1 * 90, zoom, 0, W * 0.5, H * 0.51)
    if V:
        brand(W / 2, 206, 42, a, "center")
        text(L("过去 30 天", "Last 30 days"), W / 2, yy + 126, 43, 1, SOFT, a, "center")
    heading(
        L("按模型查看用量和费用", "Usage and cost by model"),
        t,
        4.42,
        yy - 42 * speed,
        1 - e(t, 7.59, 7.92),
    )
    heading(L("对比每个模型的回合耗时", "Compare turn times by model"), t, 7.9, yy)
    grid(x - 70, y - 63, 1716 * z, 815 * z, a * 0.8, 38)
    push(x, y, z)
    shadow(0, 0, 1576, h + 30, 24, a, 1.05)
    clip(0, 0, 1576, h + 30, 24)
    # Show the actual localized UI, only revealing colored data on the cut.
    if speed < 1:
        picture(shot("stats"), 0, 0, 1576, src=(0, 0, 1576, 728), a=a)
        if t < 4.8:
            rect(107, 340, 1450, 324, 0, PAPER, a * (1 - e(t, 4.38, 4.78)))
        dim = e(t, 5.5, 6.4) * (1 - e(t, 7.55, 8.03))
        if dim:
            tops = [
                636,
                642,
                582,
                602,
                582,
                610,
                603,
                634,
                622,
                568,
                540,
                550,
                566,
                616,
                624,
                641,
                615,
                553,
                552,
                566,
                522,
                638,
                630,
                530,
                579,
                534,
                572,
                586,
                647,
                650,
            ]
            for i, top in enumerate(tops):
                rect(118 + i * 47.59, 304, 36, top - 304, 0, PAPER, 0.65 * dim)
    if speed > 0:
        clip(0, 0, max(1, 1576 * speed), 746)
        picture(shot("speed"), 0, 0, 1576, src=(0, 0, 1576, 666))
        # The moving wipe follows the graph from its first to its last day.
        edge = mix(105, 1560, e(t, 7.88, 9.67))
        clip(edge, 390, 1600 - edge, 204)
        rect(107, 393, 1448, 201, 0, "#fbf9f7")
        line(113, 430, 1540, 430, LINE, speed, 1.8)
        pop()
        if 8.1 < t < 9.61:
            line(edge, 233, edge, 602, INK, gate(t, 8.1, 9.61) * 0.36, 1.5)
        pop()
        if speed < 0.999:
            line(speed * 1576, 0, speed * 1576, 724, CLAY, 0.67, 2)
    pop()
    pop()
    # A pulled-forward table line, sized to be read on a phone.
    f = out(t, 5.47, 6.25)
    if f:
        dy = (1 - f) * 63
        cx = W / 2
        cy = (1110 if V else 852) + dy - 57 * speed
        d = 1.0 if V else 1.08
        ww = 882 if V else 1240
        hh = 326 if V else 168
        push(cx, cy, d * (0.928 + 0.072 * f), 0, ww / 2, 0)
        layer(f)
        shadow(0, 0, ww, hh, 24, c=WHITE)
        ball(50, 57 if V else 84, 12, BLUE)
        text(MODELS[0], 81, 57 if V else 84, 43 if V else 39, 2, track=-0.034)
        if V:
            line(38, 113, ww - 38, 113, LINE, 1, 2)
        groups = [
            [
                (L("用量占比", "Share"), "38.7%"),
                ("Token" if not EN else "Tokens", "2.79B"),
                (L("估算费用", "Est. cost"), "$3,256"),
            ],
            [
                ("P50", L("47 秒", "47 s")),
                ("P90", L("4 分 21 秒", "4m 21s")),
                (L("回合数", "Turns"), "975"),
            ],
        ]
        for j, group in enumerate(groups):
            k = 1 - e(t, 7.60, 7.91) if not j else 1.0
            for i, (label, value) in enumerate(group):
                x0 = 47 + i * 276 if V else 455 + i * 244
                if not V:
                    line(x0 - 35, 38, x0 - 35, 130, LINE, 0.86, 1.6)
                readout(
                    t,
                    x0,
                    (169 if V else 50) - (1 - k) * 37,
                    label,
                    value,
                    (5.58 if not j else 7.95) + i * 0.076,
                    k,
                    222 if V else 184,
                )
        pop()
        pop()
    pop()
    pop()
    if 4.71 < t < 6.51:
        # Cursor settles over the first item of the legend.
        r = out(t, 4.71, 5.47)
        pointer(x + z * mix(800, 351, r), y + z * mix(448, 139, r), t, 5.49, gate(t, 4.71, 6.5, 0.29))
    if 9.5 < t < 11.28:
        px = x + z * 1505
        py = y + z * 466
        f = gate(t, 9.5, 11.27, 0.38)
        ball(px, py, 19 * z, BLUE, 0.18 * f)
        ball(px, py, 29 * z, BLUE, 0.36 * f, 2)
    if 10.83 < t < 12.33:
        # One plotted point leaves the graph to become the session playhead.
        f = e(t, 10.88, 12.13)
        px = mix(x + z * 1505, W * 0.5, f)
        py = mix(y + z * 466, H * 0.49, f) - sin(pi * f) * 94
        b = gate(t, 10.83, 12.3, 0.28)
        if 11.47 < t < 12.3:
            b1 = gate(t, 11.47, 12.3, 0.34)
            for j in range(1, 4):
                ball(px, py, 60 + j * 105 * e(t, 11.56, 12.4), BLUE, 0.49 * b1 / j, 3)
            reticle(px, py, 130 + 347 * e(t, 11.5, 12.3), 0.69 * b1, 3 * t)
        ball(px, py, (11 + 39 * sin(pi * f) + 58 * gate(t, 11.51, 12.25, 0.34)), WHITE, b)
        ball(px, py, (7 + 32 * sin(pi * f) + 50 * gate(t, 11.51, 12.25, 0.34)), BLUE, b)


def draw(t):
    if t < 4.86:
        intro(t)
    if 4.21 < t < 12.31:
        stats(t)
    if 11.59 < t < 16.72:
        session(t)
    if 15.76 < t < 20.35:
        cache_stack(t)
    if 19.76 < t < 24.5:
        finding(t)
    if 23.75 < t < 28.3:
        note(t)
    if 27.84 < t < 33.42:
        tray(t)
    if 4.2 < t < 33.45:
        sample(gate(t, 4.2, 33.14, 0.46))
    if t > 32.82:
        outro(t)


def session(t):
    f = out(t, 11.73, 12.74)
    select = e(t, 13.40, 14.14)
    exit1 = e(t, 15.57, 16.125)
    # Pull the real session table forward, with a short lens move to the
    # selected request. The English sample is a different session.
    px = mix(W * 0.49, 540 if V else 1343, f)
    py = mix(H * 0.52, 1130 if V else 519, f) + select * (5 if V else 6)
    zoom = (1.013 if V else 0.94) * (0.6 + 0.4 * f + 0.065 * select)
    layer(e(t, 11.82, 12.21) * (1 - exit1))
    push(W / 2 - 172 * exit1, H / 2, 1 - 0.116 * exit1, 0, W / 2, H / 2)
    al = "center" if V else "left"
    x = 540 if V else 124
    y = 236 if V else 286
    grid(px - 509, py - 488, 1019, 986, 0.8 * f, 36)
    push(px, py, zoom, -5 * (1 - f), 384, 478)
    shadow(-14, 0, 794, 956, 31, size=1.28)
    clip(-14, 0, 794, 956, 31)
    picture(shot("session"), 0, 0, 765, src=(0, 0, 765, 956))
    row = L(356, 236)
    for i in range(13):
        y0 = 146 + i * 60
        k = out(t, 11.88 + 0.056 * i, 12.40 + 0.056 * i)
        rect(2, y0, 758, 61, 0, "#fbf9f7", 1 - k)
    band = gate(t, 13.27, 15.94, 0.4)
    rect(27, row - 30, 723, 60, 6, CLAY, 0.93 * band, 3)
    if V:
        # The request inspector is revealed from the selected row on mobile.
        yy = row + 135 - 71 * select
        if select:
            layer(select)
            shadow(-1, yy, 775, 316, 19, c="#fbf9f7")
            picture(shot("session"), 14, yy + 13, 740, src=(825, 0, 746, 175))
            line(29, yy + 190, 737, yy + 190, LINE, 1, 1.8)
            text(L("首 Token", "First token"), 36, yy + 247, 32, 1, SOFT)
            text(L("1.2 秒", "646 ms"), 720, yy + 246, 48, 2, INK, 1, "right")
            pop()
    pointer(
        mix(625, 378, out(t, 12.6, 13.44)),
        mix(596, row + 6, out(t, 12.6, 13.44)),
        t,
        13.43,
        gate(t, 12.63, 14.22, 0.29),
        1.12,
    )
    pop()
    pop()
    a = 1 - e(t, 13.35, 13.84)
    if a:
        dy = -55 * (1 - a)
        rise(L("展开一个回合", "Inside one turn"), x, y + dy, 64, t, 12.01, 0.65, 2, INK, a, al)
        rise(
            L("26 秒", "12 s"),
            x - 6,
            y + dy + (166 if V else 189),
            183 if V else 204,
            t,
            12.08,
            0.7,
            2,
            INK,
            a,
            al,
        )
        rise(
            L("逐步查看模型请求和工具调用", "Model requests and tool calls, step by step."),
            x,
            y + dy + (329 if V else 386),
            40 if V else 42,
            t,
            12.26,
            0.6,
            1,
            SOFT,
            a,
            al,
            782,
        )
    if t > 13.49:
        rise(
            L("这次模型请求用了 2.7 秒", "One model request took 1.7 s"),
            x,
            y + 1,
            55 if V else 53,
            t,
            13.57,
            0.68,
            2,
            INK,
            1,
            al,
            794,
        )
        rise(
            L("首个 Token 等了", "Time to first token"),
            x,
            y + (105 if V else 142),
            43,
            t,
            13.74,
            0.62,
            1,
            SOFT,
            1,
            al,
        )
        rise(L("1.2 秒", "646 ms"), x - 4, y + (247 if V else 282), 157, t, 13.79, 0.7, 2, INK, 1, al)
        if not V:
            k = out(t, 13.67, 14.47)
            layer(k)
            push(x, y + 411 + (1 - k) * 60, 1)
            shadow(-15, -14, 757, 193, 20, size=0.55, c="#fbf9f7")
            picture(shot("session"), 0, 0, 725, src=(825, 0, 746, 171))
            pop()
            pop()
    pop()
    pop()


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
    rise(L("过去 7 天", "In the last 7 days"), x, y, 43, t, 16.06, 0.68, 1, SOFT, a, al)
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
    title = L("从触发点找到对应的会话", "Trace a cache miss to its session")
    heading(title, t, 20.05, 352 if V else 145, 1)
    if V:
        brand(x, 201, 41, 1, "center")
    # The README and website use different examples. Use the localized
    # desktop PNG for the English finding so its example title is English too.
    w = 924 if V else 1600
    h = w * L(420 / 1576, 411 / 1940)
    y = (665 if V else 376) - lift * (66 if V else 81) + 160 * (1 - intro1)
    z = (0.82 + 0.18 * intro1) * (1 + 0.025 * lift)
    push(x, y, z, (1 - intro1) * 2.4, w / 2, 0)
    shadow(-18, -68, w + 36, h + 94, 28, c=L("#fbf9f7", PAPER))
    ball(28, -24, 8, CLAY)
    text(L("发现", "Findings"), 49, -24, 31, 2)
    line(12, 6, w - 12, 6, LINE, 1, 1.4)
    if EN:
        picture("media/en/findings.png", 0, 16, w, h, (397, 232, 1940, 411))
    else:
        picture(shot("findings"), 0, 16, w, h, (0, 0, 1576, 420))
    y1 = h * L(0.411, 0.411) + 16
    x1 = w * L(0.014, 0.007)
    width = w * L(0.68, 0.73)
    rect(x1, y1, width, h * 0.199, 8, CLAY, lift * 0.92, 3)
    # Anchor the enlargement to the evidence row, not to the dollar estimate.
    cx = w * L(0.41, 0.375)
    pointer(
        mix(w * 0.81, cx, out(t, 20.44, 21.24)),
        mix(h * 0.79, y1 + h * 0.107, out(t, 20.44, 21.24)),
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
    # Softly flexing rows of dots behind the handover.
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


def note(t):
    a = e(t, 23.79, 24.11) * (1 - e(t, 27.71, 28.09))
    f = out(t, 23.79, 24.67)
    carry = e(t, 25.45, 26.37)
    cy = H * (0.522 if V else 0.55)
    cx = W / 2
    a1 = 1 - e(t, 25.49, 25.92)
    h = 395 if V else 195
    dotwave(t, a, cy + 58)
    if V:
        brand(cx, 210, 42, a, "center")
    heading(
        L("离开前，让 agent 写份交接说明", "Before a break, ask for a handover note"),
        t,
        24.06,
        h - 40 * (1 - a1),
        a * a1,
    )
    heading(L("回来后，把说明贴进新会话", "Paste it into a new session when you return"), t, 25.89, h, a)
    w = 886 if V else 1180
    msg1 = L("已写好迁移脚本初稿。", "The pagination fix is in place.")
    msg2 = L("下一步，先在测试库验证。", "Next, check the last page with the new test.")
    y = cy - 202 + (1 - f) * 250 + 60 * e(t, 27.74, 28.35)
    layer(a)
    # Source page and empty prompt move independently. The selected two
    # lines physically travel from one to the other on the copy/paste beat.
    if carry < 1:
        push(cx - w / 2 - carry * W * 1.15, y, 1, -3.5 * (1 - f) + carry * 6)
        for i in (2, 1):
            push(w / 2, 226, 1, -i * 2.8, w / 2, 202)
            shadow(0, 0, w, 419, 23, size=0.4, c=PAPER)
            pop()
        shadow(0, 0, w, 419, 23, c=WHITE)
        for i in range(5):
            line(49, 159 + i * 50, w - 48, 159 + i * 50, LINE, 0.48, 1.5)
        rect(56, 47, 34, 42, 5, SOFT, 1, 2.7)
        line(65, 60, 81, 60, SOFT, 1, 2.3)
        line(65, 70, 81, 70, SOFT, 1, 2.3)
        text(L("交接说明.md", "handover.md"), 115, 67, 36, 1, SOFT)
        pop()
    if carry:
        push(cx + (1 - carry) * W * 1.06, y + 31, 1, (1 - carry) * 4, w / 2, 0)
        shadow(0, 0, w, 438, 31, c=WHITE)
        line(0, 108, w, 108, LINE, 1, 2)
        ball(68, 55, 19, INK, 1, 2.7)
        line(59, 55, 77, 55, INK, 1, 2.7)
        line(68, 46, 68, 64, INK, 1, 2.7)
        text(L("新会话", "New session"), 112, 55, 37, 2)
        ball(w - 79, 368, 36, INK)
        line(w - 79, 353, w - 79, 383, WHITE, 1, 4)
        path([(w - 92, 366), (w - 79, 353), (w - 66, 366)], WHITE, 1, 4)
        pop()
    push(
        cx,
        y + 204 + 57 * carry - 108 * sin(pi * carry),
        1 + 0.063 * sin(pi * carry),
        -3 * sin(pi * carry),
        w / 2,
        0,
    )
    highlight = gate(t, 25.19, 26.72, 0.23)
    ty = [-12, 79]
    for i, s in enumerate([msg1, msg2]):
        size = 49 if V else 47
        maxw = w - 137
        width = min(tw(s, size, 1), maxw)
        clip(45, ty[i] - 43, (w - 56) * max(0.0001, out(t, 24.24 + i * 0.33, 24.93 + i * 0.33)), 92)
        rect(54, ty[i] - 39, width + 24, 80, 8, BLUE, 0.16 * highlight)
        text(s, 66, ty[i], size, 1, maxw=maxw)
        pop()
    line(
        72 + width,
        ty[1] - 25,
        72 + width,
        ty[1] + 25,
        INK,
        0.9 * gate(t, 26.43, 27.91, 0.17) * (0.5 + 0.5 * cos(9 * t)),
        3,
    )
    pop()
    pop()
    # Shortcut labels distinguish the illustrative prompt from product UI.
    for i, (s, start, end) in enumerate(
        [(L("复制", "Copy"), 25.17, 25.95), (L("粘贴", "Paste"), 26.04, 27.83)]
    ):
        b = gate(t, start, end, 0.2)
        if b:
            q = cy + (394 if V else 331) + 25 * (1 - b)
            text(s, cx - 118, q, 34, 1, SOFT, b, "right")
            for j, label in enumerate(["⌘", "C" if not i else "V"]):
                x = cx - 75 + j * 91
                rect(x, q - 36, 73, 73, 15, WELL, b)
                rect(x, q - 36, 73, 73, 15, MUTE, 0.61 * b, 2)
                if j == 0:
                    # Draw the shortcut symbol without a platform emoji font.
                    rect(x + 24, q - 12, 25, 25, 0, INK, b, 3.1)
                    for xx, yy in [(16, -20), (57, -20), (16, 21), (57, 21)]:
                        ball(x + xx, q + yy, 8, INK, b, 3.1)
                else:
                    text(label, x + 36, q, 39, 1, INK, b, "center")


# Menu bar re-typeset from site/{zh/,}index.html at 2x. Keep the same model
# totals, costs, reset preview time and usage fractions on every frame.
def meter(i, progress, focus=0):
    used = [23, 59, 41, 18][i]
    label = [
        L("Codex 5 小时额度", "Codex 5-hour limit"),
        L("Codex 周额度", "Codex weekly limit"),
        L("Claude Code 5 小时额度", "Claude Code 5-hour limit"),
        L("Claude Code 周额度", "Claude Code weekly limit"),
    ][i]
    reset = L(
        ["2 小时 13 分钟后重置", "3 天 20 小时后重置", "3 小时 5 分钟后重置", "5 天 2 小时后重置"],
        ["Resets in 2h 13m", "Resets in 3d 20h", "Resets in 3h 5m", "Resets in 5d 2h"],
    )[i]
    text(label, 0, 12, 26, 1)
    if i == 1:
        x = tw(label, 26, 1) + 12
        s = L("预告 16:15 前", "By 16:15")
        text(s, x, 12, 25, 2)
        for j in range(0, int(tw(s, 25, 2)), 5):
            ball(x + j, 32, 1.2, SOFT)
        if focus:
            rect(x - 9, -11, tw(s, 25, 2) + 20, 51, 8, CLAY, focus, 2)
    text(reset, 624, 12, 24, 0, SOFT, 1, "right")
    rect(0, 62, 478, 8, 4, "#e7e6e1")
    rect(0, 62, 478 * progress * used * 0.01, 8, 4, SOFT)
    text(L(f"已用 {used}%", f"{used}% used"), 624, 66, 25, 1, INK, 1, "right")


def tray(t):
    k = e(t, 28.4, 29.56)
    b = e(t, 30.28, 31.13)
    close = e(t, 32.64, 33.46)
    a = e(t, 28.01, 28.35) * (1 - e(t, 32.73, 33.15))
    if not a:
        return
    x = mix(W / 2, 540 if V else 515, k)
    y = mix(H * 0.50, 478 if V else 64, k)
    z = mix(1.31 if V else 2.04, 1.078 if V else 0.913, k)
    grid(0, y + 98, W, 1094, a * (1 - close) * 0.68, 36)
    layer(a)
    push(x, y - 141 * close, z, 0, 340, 28)
    shadow(0, 0, 680, 56, 13, size=0.48, c="#f0efe9")
    ball(247, 28, 12, SOFT, 1, 2)
    rect(281, 17, 28, 22, 5, SOFT, 1, 2)
    rect(336, 17, 43, 22, 5, SOFT, 1, 2)
    rect(382, 24, 3, 9, 1, SOFT)
    rect(340, 21, 25, 14, 2, SOFT)
    rect(404, 5, 142, 46, 8, "#e0ded7", e(t, 28.23, 28.56))
    ball(424, 28, 8, INK)
    text("66.5M", 446, 28, 28, 2)
    text("13:15", 658, 28, 27, 1, INK, 1, "right", track=0.012)
    f = out(t, 28.72, 29.93)
    if f:
        layer(min(1, 1.8 * f))
        push(465, 69, 0.904 + 0.096 * f, 0, 465, 0)
        clip(-100, -28, 880, 1137 * f)
        shadow(0, 0, 680, 995, 24, size=1.18, c=WHITE)
        text(L("今天，截至 13:15", "Today, as of 13:15"), 28, 46, 25, 0, SOFT)
        text("66.5M", 28, 105, 64, 2)
        text(L("Token", "Tokens"), 217, 116, 28, 0, SOFT)
        text(L("费用", "Cost"), 652, 76, 25, 0, SOFT, 1, "right")
        text("$73.33", 652, 117, 34, 2, INK, 1, "right")
        line(0, 161, 680, 161, LINE)
        text(L("今天的 Token 和费用，按模型", "Today’s tokens and cost by model"), 28, 199, 26, 0, SOFT)
        ends = [0, 247, 399, 532, 595, 609, 623]
        cols = [BLUE, ORANGE, GREEN, YELLOW, VIOLET, "#b3b1a8"]
        labels = MODELS[:4] + [MODELS[6], L("其他", "Other")]
        for i, (s, c) in enumerate(zip(labels, cols)):
            p = out(t, 28.97 + i * 0.046, 29.63 + i * 0.046)
            rect(28 + ends[i], 230, (ends[i + 1] - ends[i] - 3) * p, 16, 3, c)
            yy = 281 + i * 48
            ball(36, yy, 8, c)
            text(s, 60, yy, 27, 1)
            text(
                ["$33.96", "$32.57", "$4.89", "$1.53", L("无价格", "No price"), "$0.38"][i],
                530,
                yy,
                26,
                0,
                SOFT,
                1,
                "right",
            )
            text(["27.0M", "16.3M", "14.4M", "6.5M", "1.1M", "1.2M"][i], 652, yy, 27, 1, INK, 1, "right")
        line(0, 568, 680, 568, LINE)
        for i in range(4):
            push(28, 584 + i * 100)
            meter(i, out(t, 29.19 + i * 0.059, 30.37 + i * 0.059))
            pop()
        pop()
        pop()
        pop()
    pointer(
        mix(631, 484, out(t, 28.0, 28.51)),
        mix(180, 32, out(t, 28.0, 28.51)),
        t,
        28.53,
        gate(t, 27.99, 29.44, 0.36),
    )
    pop()
    if V:
        heading("菜单栏里的额度和重置提醒", t, 28.77, 294)
        brand(W / 2, 163, 41, k, "center")
    else:
        tx = 980
        rise(
            L("套餐额度和重置提醒", "Plan limits and"),
            tx,
            345,
            91,
            t,
            29.25,
            0.71,
            2,
            INK,
            1,
            "left",
            833,
        )
        rise(L("就在菜单栏里", "reset alerts"), tx, 466, 98, t, 29.38, 0.71, 2, INK, 1, "left", 826)
        if EN:
            rise("Right in your menu bar.", tx, 583, 44, t, 29.56, 0.72, 1, SOFT)
    if b:
        # Lift the exact weekly meter into a magnifying lens.
        x1 = x
        y1 = y + (69 + 684 + 39 - 28) * z
        mx = mix(x1, 540 if V else 1384, b)
        my = mix(y1, 1327 if V else 778, b) - 141 * close
        if V:
            rect(0, 410, W, 1230, 0, PAPER, 0.61 * b)
        if not V:
            line(x1 + 300, y1 - 141 * close, x1 + 312 + (mx - x1 - 722) * b, my, SOFT, 0.57 * b, 1.6)
            ball(x1 + 300, y1 - 141 * close, 6, CLAY, b)
        push(mx, my, mix(z, 1.32 if V else 1.22, b), 0, 312, 40)
        shadow(-32, -24, 688, 140, 19, 1, 0.46 + 0.55 * b, c=WHITE)
        meter(1, 1, e(t, 30.95, 31.45))
        pop()
    pop()


def icon(x, y, sz, a=1):
    size = sz * 1.246
    rect(x - sz * 0.48, y - sz * 0.4, sz * 0.96, sz * 0.96, sz * 0.22, INK, 0.17 * a, blur=sz * 0.07)
    picture("media/app-source.png", x - size / 2, y - size / 2, size, a=a)


def outro(t):
    lock = out(t, 32.979, 33.94)
    finish = e(t, 36.07, 37.38)
    x = W / 2
    yy = 756 if V else 384
    endy = 695 if V else 449
    # A first-party application icon sits inside a dot-matrix lock.
    ty = yy + 95 * (1 - lock)
    a = gate(t, 33.09, 36.98, 0.68)
    if a:
        dotwave(t, a * 0.4, yy + 31)
        layer(a)
        push(x, ty, 1 if not V else 1.16)
        reticle(0, 0, 290, 0.37 * a, t)
        # Stippled silhouette, cut out around the application icon.
        for i in range(22):
            p = out(t, 32.95 + i * 0.019, 33.54 + i * 0.019)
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
        latch = out(t, 33.35, 34.18)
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
    b = 1 - e(t, 36.02, 36.68)
    y = (1193 if V else 761) - (1 - b) * 75
    rise(
        L("只读本机会话文件", "Read-only access to local sessions"),
        x,
        y,
        86,
        t,
        33.33,
        0.67,
        2,
        INK,
        b,
        "center",
        902 if V else 1616,
    )
    if V:
        rise("对话正文不写入数据库", x, y + 135, 49, t, 33.64, 0.65, 1, SOFT, b, "center")
        rise("无需 API Key", x, y + 211, 49, t, 33.77, 0.65, 1, SOFT, b, "center")
    else:
        rise(
            L(
                "对话正文不写入数据库，无需 API Key",
                "No API key needed. Prompts and replies stay out of the database.",
            ),
            x,
            y + 130,
            45,
            t,
            33.61,
            0.71,
            1,
            SOFT,
            b,
            "center",
            1680,
        )
    if t > 37.03:
        f = out(t, 37.03, 37.66)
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
            37.26,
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
            37.46,
            0.63,
            1,
            SOFT,
            1,
            "center",
        )
