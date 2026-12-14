# /// script
# requires-python = ">=3.12,<3.13"
# dependencies = [
#   "numpy==2.5.5",
#   "scipy==1.18.1",
#   "skia-python==144.1",
# ]
# ///
"""Offline rendering and still-frame QC for the TokenDot commercial."""

import argparse
import subprocess
import tempfile
import time
from pathlib import Path

import film
import numpy as np
import skia as sk
from timing import DURATION, TEASER_END


def main():
    p = argparse.ArgumentParser()
    p.add_argument("--lang", choices=["zh", "en"], default="zh")
    p.add_argument("--portrait", action="store_true")
    cuts = p.add_mutually_exclusive_group()
    cuts.add_argument("--teaser", action="store_true", help="Render the 20-second trace cut.")
    cuts.add_argument("--upload-cut", action="store_true", help="Render the 20-second upload diagnosis.")
    p.add_argument("--fps", type=int, default=60)
    p.add_argument("--short", type=int, default=1080)
    p.add_argument("--still", type=float, nargs="+")
    p.add_argument("--out", type=Path, default=film.ROOT.parent)
    p.add_argument("--proof", action="store_true")
    p.add_argument("--start", type=float, default=0)
    p.add_argument("--stop", type=float)
    p.add_argument("--audio", type=Path)
    o = p.parse_args()
    duration = TEASER_END if o.teaser or o.upload_cut else DURATION
    if o.stop is None:
        o.stop = duration
    if not 0 <= o.start < o.stop <= duration or min(o.fps, o.short) <= 0:
        p.error("Invalid time range, frame rate or resolution")
    if o.portrait and o.lang == "en":
        p.error("The portrait composition uses Chinese text only")
    film.setup(o.portrait, o.lang == "en")
    o.out.mkdir(parents=True, exist_ok=True)
    name = "TokenDot-" + o.lang + ("-vertical" if o.portrait else "")
    if o.teaser or o.upload_cut:
        name += "-upload-20s" if o.upload_cut else "-20s"
    z = o.short / 1080
    w, h = [2 * round(n * z / 2) for n in [film.W, film.H]]
    buf = np.zeros((h, w, 4), np.uint8)
    surface = sk.Surface.MakeRasterDirect(
        sk.ImageInfo.Make(w, h, sk.ColorType.kRGBA_8888_ColorType, sk.AlphaType.kPremul_AlphaType), buf
    )
    cn = surface.getCanvas()
    cn.scale(z, z)
    film.cn = cn

    def frame(t):
        state = cn.getSaveCount()
        cn.clear(film.color(film.PAPER))
        cn.drawImage(film.paper(film.W, film.H), 0, 0, film.SAMPLE)
        film.draw(t, teaser=o.teaser, upload_cut=o.upload_cut)
        assert state == cn.getSaveCount(), "Unbalanced canvas at " + str(t)
        surface.flushAndSubmit()

    if o.still:
        for t in o.still:
            frame(t)
            surface.makeImageSnapshot().save(str(o.out / f"{name}-{t:05.2f}.png"), sk.kPNG)
        return
    fps = o.fps
    n = round((o.stop - o.start) * fps)
    start = time.monotonic()
    with tempfile.TemporaryDirectory() as tmp:
        mix = o.audio or Path(tmp) / "mix.wav"
        if not o.audio:
            import sound

            sound.write(mix, teaser=o.teaser, upload_cut=o.upload_cut)
        tmpfile = Path(tmp) / "video.mp4"
        cmd = [
            "ffmpeg",
            "-nostdin",
            "-loglevel",
            "error",
            "-y",
            "-f",
            "rawvideo",
            "-pix_fmt",
            "rgba",
            "-s",
            f"{w}x{h}",
            "-r",
            str(fps),
            "-i",
            "-",
            "-ss",
            str(o.start),
            "-t",
            str(n / fps),
            "-i",
            str(mix),
            "-map",
            "0:v",
            "-map",
            "1:a",
            "-vf",
            (
                "scale=in_range=full:out_range=tv:out_color_matrix=bt709:flags=lanczos+accurate_rnd,"
                "format=yuv420p,setparams=range=tv:color_primaries=bt709:color_trc=bt709:colorspace=bt709"
            ),
            "-color_primaries",
            "bt709",
            "-color_trc",
            "bt709",
            "-colorspace",
            "bt709",
            "-c:v",
            "libx264",
            "-x264-params",
            "colorprim=bt709:transfer=bt709:colormatrix=bt709",
            "-preset",
            "veryfast" if o.proof else "slow",
            "-crf",
            "20" if o.proof else "16",
            "-threads",
            "6",
            "-g",
            str(fps * 2),
            "-profile:v",
            "high",
            "-c:a",
            "aac",
            "-b:a",
            "224k",
            "-ar",
            "48000",
            "-metadata",
            "title=TokenDot | " + film.L("给 coding agents 拍张 X 光", "X-ray your coding agents."),
            "-movflags",
            "+faststart",
            str(tmpfile),
        ]
        proc = subprocess.Popen(cmd, stdin=subprocess.PIPE)
        try:
            for i in range(n):
                t = o.start + i / fps
                # Sample a short shutter interval for the fastest particle
                # moves. Keep data and text tack-sharp in the remaining shots.
                if not o.proof and (t < 2.72 or 3.96 < t < 4.89):
                    accum = np.zeros_like(buf, dtype=np.uint16)
                    for step in (-0.2, 0, 0.2):
                        frame(max(0, t + step / fps))
                        accum += buf
                    np.floor_divide(accum + 1, 3, out=buf, casting="unsafe")
                else:
                    frame(t)
                proc.stdin.write(buf.data)
                if i % (fps * 4) == 0:
                    print(f"{name} {i}/{n} ({time.monotonic() - start:.1f}s)", flush=True)
        finally:
            proc.stdin.close()
            ret = proc.wait()
        if ret:
            raise SystemExit(ret)
        import shutil

        shutil.move(str(tmpfile), o.out / (name + ".mp4"))
    print(f"{name} finished in {time.monotonic() - start:.1f}s", flush=True)


if __name__ == "__main__":
    main()
