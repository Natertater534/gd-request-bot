#!/usr/bin/env python3
"""Makes the bot's built-in sound effects (web/assets/sfx/*.wav).

Every sound here is synthesized from scratch with sine waves, noise and
envelopes: nothing is sampled or copied from a game or a sound library, so the
set can ship with the bot and its source.

    python3 tools/sfx/make_sfx.py            # writes into web/assets/sfx
    python3 tools/sfx/make_sfx.py some/dir   # or somewhere else

Needs numpy. 44.1 kHz, 16-bit, mono.
"""
import os
import sys
import wave

import numpy as np

SR = 44100
rng = np.random.default_rng(7)  # fixed seed: the same files every run


def t_axis(secs):
    return np.arange(int(SR * secs)) / SR


def env_exp(t, decay, attack=0.004):
    """Fast linear attack, exponential decay."""
    return np.minimum(1.0, t / attack) * np.exp(-t / decay)


def osc(freq, t, shape="sine"):
    """Oscillator with a (possibly time-varying) frequency in Hz."""
    phase = 2 * np.pi * np.cumsum(np.broadcast_to(freq, t.shape)) / SR
    if shape == "sine":
        return np.sin(phase)
    if shape == "tri":
        return 2 / np.pi * np.arcsin(np.sin(phase))
    if shape == "soft":  # a rounded square: a few odd harmonics
        return (np.sin(phase) + np.sin(3 * phase) / 3 + np.sin(5 * phase) / 5) * 0.8
    raise ValueError(shape)


def lowpass(x, cutoff):
    """One-pole low-pass; cutoff may vary per sample."""
    a = 1 - np.exp(-2 * np.pi * np.broadcast_to(cutoff, x.shape) / SR)
    y = np.empty_like(x)
    acc = 0.0
    for i in range(len(x)):
        acc += a[i] * (x[i] - acc)
        y[i] = acc
    return y


def highpass(x, cutoff):
    return x - lowpass(x, cutoff)


def bandpass(x, center, width=0.7):
    return highpass(lowpass(x, center * (1 + width)), center * (1 - width * 0.6))


def resonant(x, center, q=2.0):
    """A resonant band-pass (state-variable filter); center may vary per sample."""
    f = 2 * np.sin(np.pi * np.minimum(np.broadcast_to(center, x.shape), SR / 7) / SR)
    low = band = 0.0
    y = np.empty_like(x)
    for i in range(len(x)):
        low += f[i] * band
        high = x[i] - low - band / q
        band += f[i] * high
        y[i] = band
    return y


def fade_out(x, secs=0.02):
    """End on silence: a part that just stops makes a click."""
    x = np.array(x, dtype=np.float64)
    n = min(len(x), int(SR * secs))
    x[-n:] *= np.cos(np.linspace(0, np.pi / 2, n)) ** 2
    return x


def place(buf, sig, at):
    """Mix a part into the buffer; every part is faded so it never ends on a click."""
    sig = fade_out(sig)
    i = int(at * SR)
    n = min(len(sig), len(buf) - i)
    if n > 0:
        buf[i:i + n] += sig[:n]


def room(x, secs=0.22, mix=0.16):
    """A touch of room so tones don't sound dry: convolve with decaying noise."""
    x = fade_out(x)
    n = int(SR * secs)
    ir = rng.standard_normal(n) * np.exp(-np.arange(n) / (SR * secs / 5))
    ir = lowpass(ir, 5000)
    ir /= np.sqrt(np.sum(ir ** 2))
    size = len(x) + n
    wet = np.fft.irfft(np.fft.rfft(x, size) * np.fft.rfft(ir, size), size)
    out = np.zeros(size)
    out[:len(x)] = x
    return out + wet * mix


def finish(x, peak=0.82, fade=0.012, loud=0.24):
    """Trim silence, fade the ends so nothing clicks, and set the level.

    The level is set by loudness (the loudest 100 ms) with the peak as a ceiling,
    so a long tone and a short click sit at about the same volume."""
    x = np.array(x, dtype=np.float64)
    x -= np.mean(x)
    heard = np.nonzero(np.abs(x) > 1e-3 * np.max(np.abs(x)))[0]
    x = x[: heard[-1] + 1] if len(heard) else x
    x = fade_out(x, fade)
    n = int(SR * 0.002)
    x[:n] *= np.linspace(0, 1, n)
    win = min(len(x), int(SR * 0.1))
    power = np.convolve(x ** 2, np.ones(win) / win, mode="valid")
    gain = min(peak / np.max(np.abs(x)), loud / np.sqrt(np.max(power)))
    return x * gain


def bell(freq, secs, decay):
    """A small bell: the fundamental plus the usual out-of-tune bell partials."""
    t = t_axis(secs)
    out = np.zeros_like(t)
    for mult, amp, d in ((1, 1.0, 1.0), (2.76, 0.42, 0.55), (5.4, 0.2, 0.3), (8.93, 0.1, 0.18)):
        out += amp * np.sin(2 * np.pi * freq * mult * t) * env_exp(t, decay * d, 0.002)
    return out


# ---------------------------------------------------------------------------
# The sounds
# ---------------------------------------------------------------------------

def pop():
    t = t_axis(0.22)
    f = 260 + 760 * (1 - np.exp(-t / 0.018))           # a quick chirp up
    body = (osc(f, t) + 0.3 * osc(f * 2, t)) * env_exp(t, 0.045, 0.002)
    click = highpass(rng.standard_normal(len(t)), 3000) * np.exp(-t / 0.004) * 0.25
    return finish(room(body + click, 0.12, 0.1))


def whoosh():
    t = t_axis(0.6)
    sweep = 350 * (10 ** np.sin(np.pi * np.clip(t / 0.56, 0, 1)) ** 1.2)   # 350 Hz -> 3.5 kHz -> back
    n = resonant(rng.standard_normal(len(t)), sweep, 2.2) + 0.25 * lowpass(rng.standard_normal(len(t)), sweep * 0.6)
    amp = np.sin(np.pi * np.clip(t / 0.58, 0, 1)) ** 1.5
    return finish(n * amp, 0.8, 0.03)


def rise():
    t = t_axis(0.42)
    f = 300 * (2 ** (2.2 * (t / 0.4) ** 1.4))            # a bit over two octaves up
    tone = (osc(f, t, "tri") + 0.25 * osc(f * 2, t)) * np.minimum(1, t / 0.02) * (1 - (t / 0.42) ** 3)
    air = resonant(rng.standard_normal(len(t)), 1200 + 4500 * (t / 0.42), 3.0) * (t / 0.42) ** 2 * 0.2
    return finish(room(tone + air, 0.15, 0.12))


def ding():
    return finish(room(bell(1318.5, 1.1, 0.42), 0.3, 0.2), 0.8, 0.05)


def chime():
    buf = np.zeros(int(SR * 1.6))
    for i, f in enumerate((1046.5, 1318.5, 1568.0)):     # C6 E6 G6, one after another
        place(buf, bell(f, 1.2, 0.4) * (0.8 + 0.1 * i), i * 0.1)
    return finish(room(buf, 0.3, 0.2), 0.8, 0.06)


def win():
    """A short rising fanfare that lands on a chord."""
    buf = np.zeros(int(SR * 1.5))
    notes = ((523.25, 0.0), (659.25, 0.09), (783.99, 0.18), (1046.5, 0.3))
    for f, at in notes:
        t = t_axis(0.5 if f < 1000 else 0.9)
        v = (osc(f, t, "soft") * 0.6 + osc(f * 2, t) * 0.25) * env_exp(t, 0.16 if f < 1000 else 0.34, 0.006)
        place(buf, v, at)
    t = t_axis(0.9)                                       # the chord under the last note
    for f in (523.25, 659.25, 783.99):
        place(buf, osc(f, t, "tri") * env_exp(t, 0.3, 0.01) * 0.3, 0.3)
    spark = np.zeros(int(SR * 0.6))
    for _ in range(9):
        at = rng.uniform(0.0, 0.35)
        f = rng.uniform(3000, 6500)
        ts = t_axis(0.12)
        place(spark, np.sin(2 * np.pi * f * ts) * np.exp(-ts / 0.03) * 0.12, at)
    place(buf, spark, 0.32)
    return finish(room(lowpass(buf, 7000), 0.3, 0.18), 0.82, 0.06)


def coin():
    buf = np.zeros(int(SR * 0.7))
    for f, at, secs, d in ((880.0, 0.0, 0.08, 0.05), (1174.7, 0.07, 0.5, 0.17)):   # A5 then D6
        t = t_axis(secs)
        place(buf, (osc(f, t, "soft") * 0.7 + osc(f * 2, t) * 0.2) * env_exp(t, d, 0.003), at)
    return finish(room(lowpass(buf, 6000), 0.15, 0.1))


def blip():
    t = t_axis(0.09)
    return finish(osc(1046.5, t, "tri") * env_exp(t, 0.03, 0.003))


def click():
    t = t_axis(0.04)
    return finish(bandpass(rng.standard_normal(len(t)), 2600, 0.5) * np.exp(-t / 0.006) + np.sin(2 * np.pi * 1800 * t) * np.exp(-t / 0.008) * 0.5, 0.7, 0.004, 0.2)


def tick():
    t = t_axis(0.05)
    return finish(np.sin(2 * np.pi * 950 * t) * np.exp(-t / 0.007) + bandpass(rng.standard_normal(len(t)), 4200, 0.4) * np.exp(-t / 0.003) * 0.6, 0.6, 0.004, 0.16)


def hit():
    t = t_axis(0.38)
    f = 55 + 150 * np.exp(-t / 0.035)                     # a thump that drops in pitch
    body = osc(f, t) * env_exp(t, 0.11, 0.002)
    slap = lowpass(rng.standard_normal(len(t)), 1800) * np.exp(-t / 0.018) * 0.7
    return finish(np.tanh((body + slap) * 1.6), 0.85, 0.03)


def powerup():
    buf = np.zeros(int(SR * 0.75))
    scale = (392.0, 493.9, 587.3, 784.0, 987.8, 1174.7, 1568.0)     # G major, climbing
    for i, f in enumerate(scale):
        t = t_axis(0.16 if i < len(scale) - 1 else 0.4)
        place(buf, osc(f, t, "tri") * env_exp(t, 0.06 if i < len(scale) - 1 else 0.16, 0.004), i * 0.05)
    return finish(room(buf, 0.2, 0.14))


def sparkle():
    buf = np.zeros(int(SR * 0.9))
    for i in range(16):
        at = (i / 16) * 0.5 + rng.uniform(0, 0.03)
        f = rng.choice((2093, 2637, 3136, 3951, 4186, 5274))
        t = t_axis(0.3)
        place(buf, np.sin(2 * np.pi * f * t) * np.exp(-t / 0.07) * rng.uniform(0.35, 0.8), at)
    return finish(room(buf, 0.3, 0.25), 0.7, 0.08)


def alarm():
    """Timer finished: two rounds of three quick beeps."""
    buf = np.zeros(int(SR * 1.5))
    for group in range(2):
        for i in range(3):
            t = t_axis(0.1)
            beep = (np.sin(2 * np.pi * 1760 * t) + 0.5 * np.sin(2 * np.pi * 2640 * t)) * np.minimum(1, t / 0.004) * np.minimum(1, (0.1 - t) / 0.012)
            place(buf, beep, group * 0.62 + i * 0.15)
    return finish(room(buf, 0.12, 0.08), 0.78, 0.02)


def boing():
    t = t_axis(0.6)
    f = 190 + 240 * np.exp(-t / 0.16) * (1 + 0.7 * np.sin(2 * np.pi * 15 * t))
    return finish(room((osc(f, t) + 0.3 * osc(f * 2.01, t)) * env_exp(t, 0.2, 0.004), 0.15, 0.1))


def fail():
    buf = np.zeros(int(SR * 1.0))
    for i, f in enumerate((392.0, 349.2, 293.7)):          # three steps down
        t = t_axis(0.3 if i < 2 else 0.5)
        bend = f * (1 - 0.03 * (t / t[-1]) ** 2) if i == 2 else f
        place(buf, lowpass(osc(bend, t, "soft"), 2200) * env_exp(t, 0.14 if i < 2 else 0.24, 0.01), i * 0.2)
    return finish(room(buf, 0.2, 0.14))


def zap():
    t = t_axis(0.26)
    f = 2400 * np.exp(-t / 0.07) + 140
    return finish(lowpass(osc(f, t, "soft"), 5000) * env_exp(t, 0.09, 0.002))


SOUNDS = {
    "pop": pop, "whoosh": whoosh, "rise": rise, "ding": ding, "chime": chime, "win": win, "coin": coin,
    "blip": blip, "click": click, "tick": tick, "hit": hit, "powerup": powerup, "sparkle": sparkle,
    "alarm": alarm, "boing": boing, "fail": fail, "zap": zap,
}


def main():
    out = sys.argv[1] if len(sys.argv) > 1 else os.path.join(os.path.dirname(__file__), "..", "..", "web", "assets", "sfx")
    os.makedirs(out, exist_ok=True)
    for name, make in SOUNDS.items():
        x = make()
        pcm = (np.clip(x, -1, 1) * 32767).astype("<i2")
        with wave.open(os.path.join(out, name + ".wav"), "wb") as w:
            w.setnchannels(1)
            w.setsampwidth(2)
            w.setframerate(SR)
            w.writeframes(pcm.tobytes())
        print(f"{name:8s} {len(x) / SR:5.2f}s  peak {np.max(np.abs(x)):.2f}  rms {np.sqrt(np.mean(x ** 2)):.3f}")


if __name__ == "__main__":
    main()
