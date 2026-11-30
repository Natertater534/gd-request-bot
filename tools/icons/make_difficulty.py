#!/usr/bin/env python3
"""Draws the bot's built-in difficulty icons (web/assets/difficulty/*.svg).

An original set made for this bot: a badge in the difficulty's color with a
strength meter, one to five bars. Demons get a spiked badge. Nothing here is
taken from Geometry Dash's own artwork.

    python3 tools/icons/make_difficulty.py
"""
import math
import os

INK = "#0a0d24"
OUT = os.path.join(os.path.dirname(__file__), "..", "..", "web", "assets", "difficulty")

# key: (color, bars lit, spiked badge?, glyph)
ICONS = {
    "na":            ("#8b96a8", 0, False, "?"),
    "auto":          ("#e7a93b", 0, False, "play"),
    "easy":          ("#31a9f5", 1, False, None),
    "normal":        ("#3fcf4d", 2, False, None),
    "hard":          ("#f5a524", 3, False, None),
    "harder":        ("#f4623a", 4, False, None),
    "insane":        ("#f048ad", 5, False, None),
    "easy_demon":    ("#a57cf7", 1, True, None),
    "medium_demon":  ("#b14ff0", 2, True, None),
    "hard_demon":    ("#ec3348", 3, True, None),
    "insane_demon":  ("#d01f58", 4, True, None),
    "extreme_demon": ("#b3121d", 5, True, None),
}


def shade(hex_color, k):
    """Lighten (k > 0) or darken (k < 0) a #rrggbb color."""
    r, g, b = (int(hex_color[i:i + 2], 16) for i in (1, 3, 5))
    f = (lambda c: c + (255 - c) * k) if k > 0 else (lambda c: c * (1 + k))
    return "#%02x%02x%02x" % tuple(max(0, min(255, round(f(c)))) for c in (r, g, b))


def pts(points):
    return " ".join(f"{x:.1f},{y:.1f}" for x, y in points)


def hexagon():
    return [(48, 7), (83, 27.5), (83, 68.5), (48, 89), (13, 68.5), (13, 27.5)]


def burst(n=8, outer=44, inner=34):
    out = []
    for i in range(n * 2):
        r = outer if i % 2 == 0 else inner
        a = -math.pi / 2 + i * math.pi / n
        out.append((48 + r * math.cos(a), 48 + r * math.sin(a)))
    return out


def bars(lit, spiked):
    """Five bars that step up; the first `lit` are bright."""
    if spiked:
        x0, w, gap, base, h0, step = 26.5, 6.6, 2.5, 65, 10, 6.5
    else:
        x0, w, gap, base, h0, step = 23.5, 8.2, 2.9, 69, 12, 8
    out = []
    for i in range(5):
        h = h0 + i * step
        x = x0 + i * (w + gap)
        if i < lit:
            out.append(f'<rect x="{x:.1f}" y="{base - h:.1f}" width="{w}" height="{h:.1f}" rx="2.2" fill="#fff" stroke="{INK}" stroke-width="2.6"/>')
        else:
            out.append(f'<rect x="{x:.1f}" y="{base - h:.1f}" width="{w}" height="{h:.1f}" rx="2.2" fill="{INK}" opacity=".3"/>')
    return "\n  ".join(out)


def glyph(kind):
    if kind == "?":
        return (f'<text x="48" y="65" text-anchor="middle" font-family="Arial Black, Arial, sans-serif" font-weight="900" font-size="48" '
                f'fill="#fff" stroke="{INK}" stroke-width="5" paint-order="stroke" stroke-linejoin="round">?</text>')
    # auto: a play arrow
    return f'<polygon points="37,29 37,67 69,48" fill="#fff" stroke="{INK}" stroke-width="5" stroke-linejoin="round"/>'


def icon(key):
    color, lit, spiked, kind = ICONS[key]
    shape = burst() if spiked else hexagon()
    # the gloss covers the top half of the badge
    return f'''<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 96 96">
  <defs>
    <linearGradient id="g" x1="0" y1="0" x2="0" y2="1">
      <stop offset="0" stop-color="{shade(color, .32)}"/>
      <stop offset=".55" stop-color="{color}"/>
      <stop offset="1" stop-color="{shade(color, -.3)}"/>
    </linearGradient>
    <clipPath id="c"><polygon points="{pts(shape)}"/></clipPath>
  </defs>
  <polygon points="{pts([(x, y + 4) for x, y in shape])}" fill="{INK}" opacity=".45" stroke="{INK}" stroke-width="6" stroke-linejoin="round"/>
  <polygon points="{pts(shape)}" fill="url(#g)" stroke="{INK}" stroke-width="6" stroke-linejoin="round"/>
  <g clip-path="url(#c)"><ellipse cx="48" cy="12" rx="46" ry="26" fill="#fff" opacity=".2"/></g>
  {glyph(kind) if kind else bars(lit, spiked)}
</svg>
'''


def main():
    os.makedirs(OUT, exist_ok=True)
    for key in ICONS:
        with open(os.path.join(OUT, key + ".svg"), "w", encoding="utf-8") as f:
            f.write(icon(key))
    print(f"wrote {len(ICONS)} icons to {os.path.normpath(OUT)}")


if __name__ == "__main__":
    main()
