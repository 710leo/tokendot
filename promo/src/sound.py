"""Original two-channel score and Foley for TokenDot. No samples or network."""

import math
from pathlib import Path

import numpy as np
from scipy import signal
from scipy.io import wavfile
from timing import (
    CACHE_MISSES,
    DURATION,
    FAILURE_CLICK,
    INSIGHTS,
    LATENCY,
    OUTRO,
    QUALITY,
    SHORT_LATENCY,
    SHORT_OUTRO,
    SHORT_QUALITY,
    SHORT_UPLOAD,
    SPEED,
    TEASER_END,
    TRAY,
    UPLOAD,
    USAGE_CLICK,
)

SR = 48000
tau = math.tau


def freq(pitch):
    return 440 * 2 ** ((pitch - 69) / 12)


def timeline(length):
    return np.arange(round(length * SR)) / SR


def smooth(t, t0, t1):
    u = np.clip((t - t0) / (t1 - t0), 0, 1)
    return u * u * (3 - 2 * u)


def envelope(t, attack, release):
    return smooth(t, 0, attack) * (1 - smooth(t, t[-1] - release, t[-1]))


def band(samples, low, high, order=2):
    return signal.sosfilt(
        signal.butter(order, [low, high], btype="bandpass", fs=SR, output="sos"), samples
    )


def rms(samples):
    return np.sqrt(np.mean(samples**2) + 1e-12)


def mix(bus, start, samples, level, pan=0):
    offset = round(start * SR)
    n = min(len(samples), len(bus) - offset)
    if n <= 0:
        return
    if offset < 0:
        samples = samples[-offset:]
        n += offset
        offset = 0
    theta = (pan + 1) * math.pi / 4
    bus[offset : offset + n, 0] += math.cos(theta) * level * samples[:n]
    bus[offset : offset + n, 1] += math.sin(theta) * level * samples[:n]


def key(midi, duration, hard=0):
    # Struck tines shared by the chord stabs and the lead, with a quieter
    # detuned pair and a short FM component for the hammer.
    t = timeline(duration)
    p = tau * freq(midi) * t
    strike = np.exp(-t * (16 - 5 * hard))
    x = 0.72 * np.sin(p + (0.36 + hard * 0.83) * np.sin(2 * p + 0.1) * strike + 0.03 * np.sin(26 * t))
    x += 0.28 * np.sin(p * 1.002 + (0.32 + hard * 0.2) * np.sin(p * 1.998) * strike)
    x += 0.25 * np.sin(p * 2.0005 + 0.33) * np.exp(-t * 5.9)
    x += 0.084 * np.sin(p * 3.999 - 0.24) * np.exp(-t * 8.2)
    x += 0.085 * np.sin(p * 5.01 + 0.19) * np.exp(-t * 16)
    return x * envelope(t, 0.004, min(0.34, duration * 0.37)) * np.exp(-t * (1.85 + hard * 1.76))


def mallet(midi, duration=0.9):
    t = timeline(duration)
    p = tau * freq(midi) * t
    x = np.sin(p + 0.4 * np.exp(-t * 195)) * np.exp(-t * 5)
    x += 0.39 * np.sin(2.001 * p) * np.exp(-t * 9)
    x += 0.16 * np.sin(3.991 * p) * np.exp(-t * 19)
    x += 0.057 * np.sin(5.17 * p) * np.exp(-t * 33)
    return envelope(t, 0.0025, 0.06) * x


def pad(midi, length, side):
    t = timeline(length)
    x = np.zeros_like(t)
    for i, detune in enumerate((0.9965, 1.0, 1.00403)):
        p = (
            tau * freq(midi) * t * (detune + 0.00096 * side)
            + 0.11 * np.sin(3.7 * t + side)
            + i * 2.27
            + side
        )
        x += (
            np.sin(p) + 0.255 * np.sin(2 * p + 0.45) + 0.13 * np.sin(3 * p + 0.23) + 0.06 * np.sin(4 * p)
        )
    return envelope(t, 0.39, 0.83) * x / 2.2


def bass(midi, duration):
    t = timeline(duration)
    p = tau * freq(midi) * (t + 0.00145 * (1 - np.exp(-t * 55)))
    x = (
        np.sin(p)
        + 0.37 * np.sin(2 * p + 0.1)
        + 0.17 * np.sin(3 * p)
        + 0.1 * np.sin(4 * p) * np.exp(-10 * t)
    )
    x += 0.055 * np.sin(6 * p) * np.exp(-16 * t)
    return np.tanh(1.32 * x) * envelope(t, 0.014, min(0.097, duration * 0.46)) * np.exp(-t * 0.91)


def kick(fund=51):
    t = timeline(0.47)
    p = tau * (t * fund + 1.9 * (1 - np.exp(-t * 47)) + 0.63 * (1 - np.exp(-t * 218)))
    x = 1.62 * np.sin(p) * np.exp(-t * 8) + 0.29 * np.sin(2 * p + 0.32) * np.exp(-t * 21)
    return np.tanh(x) * envelope(t, 0.001, 0.1)


def finger(rng):
    t = timeline(0.24)
    noise = band(rng.standard_normal(len(t)), 850, 8300)
    clap = np.zeros(len(t))
    for start in [0, 0.006, 0.014, 0.021]:
        clap += np.exp(-np.maximum(t - start, 0) * (145 if start < 0.02 else 26)) * smooth(
            t, start, start + 0.001
        )
    x = 0.59 * noise * clap
    x += 0.54 * np.sin(tau * 186 * t + 4 * (1 - np.exp(-t * 60))) * np.exp(-t * 31)
    x += 0.09 * np.sin(tau * 760 * t) * np.exp(-t * 50)
    return envelope(t, 0.0007, 0.035) * x


def hat(rng, length=0.091):
    t = timeline(length)
    n = band(rng.standard_normal(len(t)), 6880, 14300, 3)
    x = 0.52 * n + 0.045 * sum(np.sin(tau * f * t) for f in [4207, 5418, 6921, 10210])
    return x * np.exp(-4.3 * t / length) * envelope(t, 0.0018, 0.016)


def click(rng, main=680):
    t = timeline(0.082)
    noise = band(rng.standard_normal(len(t)), 930, 8440)
    x = (0.41 * noise + 0.62 * np.sin(tau * main * t) + 0.17 * np.sin(tau * 2.66 * main * t)) * np.exp(
        -t * 113
    )
    x += 0.34 * noise * np.exp(-np.maximum(t - 0.021, 0) * 158) * smooth(t, 0.019, 0.021)
    return x * envelope(t, 0.0008, 0.009)


def air(rng, length, bright, reverse=False):
    t = timeline(length)
    n = rng.standard_normal(len(t))
    u = t / length
    y = band(n, 130, 1320) * 0.95 + band(n, 1500, 7900) * bright * 0.24
    r = y * (u**2.5) * (1 - smooth(u, 0.79, 1))
    return r[::-1] if reverse else r


def wetroom(bus, rng):
    # Short diffuse room. A longer stereo echo ties the sound design to the
    # eighth-note subdivisions without dragging the rhythm.
    t = timeline(1.37)
    for j in (0, 1):
        ir = (
            band(rng.standard_normal(len(t)), 260, 8010, 2) * np.exp(-t * 5.6) * envelope(t, 0.034, 0.34)
        )
        ir /= np.linalg.norm(ir)
        src = bus[:, j].copy()
        tail = signal.fftconvolve(src, ir, mode="full")[: len(src)]
        bus[:, j] += 0.22 * tail
    d = int(0.375 * SR)
    dup = bus.copy()
    for i in (1, 2):
        bus[d * i :] += dup[: -d * i, :: (-1 if i == 1 else 1)] * (0.196**i)


def write(path, teaser=False, upload_cut=False):
    duration = TEASER_END if teaser or upload_cut else DURATION
    cadence = SHORT_OUTRO if teaser or upload_cut else OUTRO + 3
    rng = np.random.default_rng(97710)
    drums = np.zeros((SR * duration, 2), np.float64)
    music = np.zeros_like(drums)
    bed = np.zeros_like(drums)
    fx = np.zeros_like(drums)
    t = timeline(duration)
    duck = np.ones_like(t)
    # Each 4/4 bar lasts two seconds. The first three notes return in the
    # signature at the close, then resolve on D.
    chords = [
        (38, [57, 61, 64, 66]),
        (33, [56, 59, 61, 64]),
        (31, [54, 57, 59, 62]),
        (33, [52, 57, 59, 61]),
        (35, [54, 57, 61, 62]),
        (30, [52, 54, 57, 61]),
        (31, [54, 57, 59, 62]),
        (33, [52, 57, 59, 64]),
        (35, [54, 57, 61, 62]),
        (33, [52, 57, 59, 61]),
        (31, [54, 57, 59, 62]),
        (33, [52, 57, 59, 61]),
        (38, [54, 57, 61, 64]),
        (35, [54, 57, 61, 62]),
        (31, [54, 57, 59, 62]),
        # The weekly report starts with two sparse bars. Return to the
        # full rhythm as the recommendation replaces the diagnosis.
        (35, [54, 57, 61, 62]),
        (30, [52, 54, 57, 61]),
        (31, [54, 57, 59, 62]),
        (33, [52, 57, 59, 64]),
        (31, [54, 57, 59, 62]),
        (33, [52, 57, 59, 61]),
        (35, [54, 57, 61, 62]),
        (31, [54, 57, 59, 62]),
        (33, [52, 57, 59, 64]),
        (38, [54, 57, 61, 64]),
    ]
    notes = {
        0: [(0, 74), (0.5, 69), (0.75, 76), (1.5, 78)],
        1: [(0.25, 76), (0.75, 73), (1.25, 69), (1.625, 71)],
        2: [(0, 74), (0.375, 69), (0.75, 76), (1.25, 78), (1.75, 74)],
        3: [(0.25, 73), (0.75, 71), (1.5, 69)],
        4: [(0, 66), (0.5, 69), (0.75, 74), (1.25, 73), (1.625, 71)],
        5: [(0.25, 69), (0.75, 66), (1.25, 64), (1.5, 69)],
        6: [(0, 71), (0.375, 74), (0.75, 76), (1.5, 78)],
        7: [(0.25, 76), (0.75, 73), (1.25, 69)],
        8: [(0.25, 66), (1.0, 71), (1.375, 74)],
        9: [(0.125, 73), (0.5, 69), (1.25, 64), (1.75, 69)],
        10: [(0, 74), (0.375, 69), (0.75, 76), (1.25, 78), (1.75, 81)],
        11: [(0.25, 76), (0.75, 73), (1.5, 69)],
        12: [(0, 66), (0.375, 69), (0.75, 74), (1.25, 78), (1.75, 76)],
        13: [(0.25, 74), (0.625, 71), (1.25, 69)],
        14: [(0, 71), (0.5, 74), (0.875, 69), (1.5, 66)],
        15: [(0, 74), (0.75, 78), (1.5, 73)],
        16: [(0, 69), (0.75, 73), (1.25, 76)],
        17: [(0, 74), (0.375, 71), (0.75, 69), (1.25, 74), (1.75, 78)],
        18: [(0.25, 76), (0.75, 71), (1.25, 73), (1.625, 69)],
        19: [(0, 71), (0.375, 74), (0.75, 76), (1.5, 78)],
        20: [(0.25, 76), (0.75, 73), (1.25, 69), (1.75, 71)],
        21: [(0, 74), (0.5, 69), (1.25, 66)],
        22: [(0, 71), (0.75, 69), (1.5, 66)],
    }
    # Two seconds per bar. The short editions share the original motif.
    score = list(range(8))
    if not (teaser or upload_cut):
        score += [6, 7, 8, 9, 10, 11, 12, 13, 14, 13, 15, 16, 17, 18, 19, 20, 21, 22, 23]
    score += [23, 24]
    assert len(score) * 2 == duration
    for index, bar in enumerate(score):
        root, chord = chords[bar]
        st = index * 2
        full = 2 <= bar <= 7 or 10 <= bar <= 14 or 17 <= bar <= 20
        half = bar in (1, 9, 16, 21)
        if bar != len(chords) - 1:
            for i, n in enumerate(chord):
                for side in (-1, 1):
                    mix(
                        bed,
                        st - 0.16 + 0.026 * i,
                        pad(n, 2.83, side),
                        0.037 if full else 0.045,
                        0.72 * side,
                    )
        for i, n in enumerate(chord):
            mix(music, st + 0.013 * i, key(n, 1.85), 0.083 if not full else 0.063, (i - 1.5) * 0.3)
            if full:
                mix(music, st + 0.746 + i * 0.009, key(n, 0.48, 0.37), 0.041, (1.5 - i) * 0.35)
        for i, (offset, n) in enumerate(notes.get(bar, [])):
            v = 1 - 0.1 * (i % 3)
            mix(music, st + offset, key(n, 1.13, 0.85), 0.139 * v, math.sin(i * 4 + bar) * 0.23)
            mix(music, st + offset + 0.004, mallet(n + 12, 0.57), 0.044 * v, math.cos(bar - i) * 0.37)
        if full:
            seq = (
                [(0, 0, 0.36), (0.75, 0, 0.31), (1.23, 12, 0.19), (1.58, 7, 0.29)]
                if bar % 2 == 0
                else [(0, 0, 0.58), (0.88, 7, 0.21), (1.26, 12, 0.37)]
            )
        else:
            seq = [(0, 0, 1.4)]
        for start, jump, d in seq:
            mix(bed, st + start, bass(root + jump, d), 0.285 if full else 0.206)
        hits = (
            ([0, 0.75, 1.50] if bar % 2 == 0 else [0, 1.0, 1.37])
            if full
            else [0, 1.0]
            if half
            else [0]
            if bar in (0, 8, 15, 23, 24)
            else []
        )
        for off in hits:
            level = 0.60 if full else 0.39
            mix(drums, st + off, kick(51 if full else 48), level * (1 if off == 0 else 0.79))
            i = int(SR * (st + off))
            u = timeline(0.285)
            duck[i : i + len(u)] *= 1 - 0.36 * np.exp(-u * 11.6)
        if full or half:
            for beat in [0.506, 1.505]:
                mix(drums, st + beat, finger(rng), 0.229 if full else 0.118, rng.uniform(-0.15, 0.15))
            for j in range(16):
                if j % 2 == 1 and (j + bar) % 4 != 0:
                    continue
                strength = (
                    [0.056, 0.061, 0.136, 0.05][j % 4] * (1 if full else 0.59) * rng.uniform(0.87, 1.13)
                )
                mix(
                    drums,
                    st + j * 0.125 + 0.013 * (j % 2) + rng.uniform(0, 0.004),
                    hat(rng, 0.157 if j == 14 else 0.085),
                    strength,
                    0.42 * math.cos(j * 2.28 + bar),
                )
        if full:
            # Muted plucks add a quieter counter rhythm.
            for j in [1, 4, 5, 7, 9, 11, 12, 14]:
                n = chord[(j + bar) % 4] + 12
                mix(
                    music,
                    st + j * 0.125 + 0.009 * (j % 2),
                    key(n, 0.244, 0.97),
                    0.039 + (0.013 if j % 2 else 0),
                    0.55 * math.cos(j * 4.2),
                )

    # The chart resolves first, then the matching model moves into its
    # trace. Give both short edits a cadence independent of the main edit.
    short = teaser or upload_cut
    upload_start = SHORT_UPLOAD if upload_cut else UPLOAD
    moves = [(0.83, 0.84, 0.19), (2.31, 0.89, 0.34), (3.16, 0.43, 0.12), (4.35, 0.7, 0.26)]
    clicks = [USAGE_CLICK]
    tones = [(0, 86, 0.117), (0.5, 81, 0.092), (0.75, 88, 0.087)]
    if not upload_cut:
        quality = SHORT_QUALITY if teaser else QUALITY
        latency = SHORT_LATENCY if teaser else LATENCY
        speed = SHORT_OUTRO if teaser else SPEED
        moves += [
            (FAILURE_CLICK + 0.59, 0.66, 0.25),
            (quality, 0.67, 0.25),
            (latency, 0.85, 0.33),
            (speed, 0.86, 0.21),
        ]
        clicks += [
            FAILURE_CLICK,
            quality + (latency - quality) * 1.32 / 4,
            latency + (speed - latency) * 2.35 / 4,
        ]
    if not teaser:
        # The two soft chimes occur when each request gets its first token.
        moves += [
            (upload_start, 0.64, 0.20),
            (upload_start + 3.35, 0.7, 0.28),
            (upload_start + 5.87, 0.69, 0.22),
        ]
        for delay, pitch, pan in [(0.87, 74, -0.23), (1.92, 81, 0.23)]:
            mix(music, upload_start + delay, mallet(pitch, 0.61), 0.083, pan)
        tones += [(upload_start + 4.98, 78, 0.062)]
        if upload_cut:
            moves += [(SHORT_OUTRO, 0.77, 0.26)]
    if not short:
        moves += [
            (CACHE_MISSES, 0.84, 0.24),
            (CACHE_MISSES + 3, 0.68, 0.2),
            (CACHE_MISSES + 3.99, 0.62, 0.14),
            (INSIGHTS, 0.85, 0.25),
            (INSIGHTS + 1.12, 0.47, 0.13),
            (INSIGHTS + 1.97, 0.53, 0.17),
            (INSIGHTS + 4.56, 0.58, 0.22),
            (TRAY, 0.61, 0.16),
            (TRAY + 1.34, 0.66, 0.24),
            (TRAY + 2.91, 0.54, 0.19),
            (OUTRO, 0.79, 0.23),
        ]
        clicks += [CACHE_MISSES + 3.92, INSIGHTS + 0.73, INSIGHTS + 5.85, TRAY + 3.06, OUTRO + 0.84]
        for i, p in enumerate([57, 62, 66, 69, 73, 78]):
            mix(music, CACHE_MISSES + i * 0.114, mallet(p, 0.64), 0.124, -0.55 + i * 0.205)
        for i in range(15):
            mix(fx, INSIGHTS + 2.23 + i * 0.036, click(rng, 560 + i * 45), 0.047, -0.28 + i * 0.064)
        tones += [
            (INSIGHTS + 2.5, 85, 0.071),
            (INSIGHTS + 4.75, 83, 0.076),
            (INSIGHTS + 5.875, 86, 0.085),
            (TRAY + 1.5, 74, 0.096),
            (TRAY + 3.26, 81, 0.096),
            (OUTRO + 0.90, 76, 0.076),
        ]
    # One light tick per day as the sphere settles into the usage columns.
    for i in range(30):
        mix(fx, 1.90 + 0.022 * i, click(rng, 372 + i * 32), 0.041, -0.74 + i * 0.05)
    moves += [(cadence + 0.84, 1.03, 0.29)]
    tones += [
        (cadence + 0.75, 74, 0.19),
        (cadence + 1.25, 69, 0.152),
        (cadence + 1.50, 76, 0.156),
        (cadence + 2.0, 78, 0.18),
        (cadence + 2.014, 86, 0.083),
    ]
    for at, d, vol in moves:
        for sign in (-1, 1):
            mix(fx, at - 0.81 * d, air(rng, d, 0.48), vol, sign * 0.64)
            mix(fx, at - 0.04, air(rng, d * 0.71, 0.57, True), vol * 0.74, -sign * 0.7)
    for at in clicks:
        mix(fx, at, click(rng, 675), 0.33, 0.12)
        mix(fx, at + 0.066, click(rng, 984), 0.22, -0.09)
        mix(fx, at + 0.026, mallet(81, 0.34), 0.056, -0.26)
    for at, n, vol in tones:
        mix(music, at, mallet(n, 1.44), vol)

    wetroom(music, rng)
    audio = music * (0.84 + 0.16 * duck[:, None]) + bed * duck[:, None] + drums + fx
    # Roll off subsonics, then gentle bus saturation and a clean release.
    audio = signal.sosfilt(signal.butter(2, 33, "highpass", fs=SR, output="sos"), audio, axis=0)
    audio = np.tanh(1.35 * audio) * envelope(t, 0.007, 1.04)[:, None]
    audio *= 0.81 / np.max(np.abs(audio))
    wavfile.write(str(path), SR, np.rint(audio * 32767).astype(np.int16))


if __name__ == "__main__":
    import sys

    write(Path(sys.argv[1]))
