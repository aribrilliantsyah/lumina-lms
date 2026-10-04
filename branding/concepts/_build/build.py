#!/usr/bin/env python3
"""Builds Lumina concept SVGs. Symbols are hand-written paths; the wordmark is constructed
from monoline strokes and expanded to outlined paths with Inkscape (stroke-to-path + union)."""
import math, os, re, subprocess, sys, tempfile

HERE = os.path.dirname(os.path.abspath(__file__))
OUT = os.path.dirname(HERE)
VER = sys.argv[1] if len(sys.argv) > 1 else "v1"

def f(x):
    return f"{x:.2f}".rstrip("0").rstrip(".")

def P(*pts):
    return "M" + " L".join(f"{f(x)} {f(y)}" for x, y in pts) + " Z"

# ---------------------------------------------------------------- symbols
def symbol_a():
    """Ear-L: L whose stem rises into a cat-ear point (45° inner edge); a disc of light sits in the open corner."""
    stem_l, stem_r, top, ear_y = 50, 102, 36, 88   # apex at (56,36); inner edge 45° to (108,88)
    base_t, base_b, base_r = 164, 216, 206
    L = P((stem_l, top), (stem_r, top + (stem_r - stem_l)), (stem_r, base_t), (base_r, base_t),
          (base_r, base_b), (stem_l, base_b))
    cx, cy, r = 162, 104, 26
    dot = f"M{f(cx - r)} {cy} A{r} {r} 0 1 1 {f(cx + r)} {cy} A{r} {r} 0 1 1 {f(cx - r)} {cy} Z"
    return [("evenodd", L + " " + dot)]

def symbol_b():
    """Cat's-eye: a disc of light with a vertical slit pupil cut out (negative space)."""
    cx, cy, R = 128, 128, 104
    disc = f"M{cx - R} {cy} A{R} {R} 0 1 1 {cx + R} {cy} A{R} {R} 0 1 1 {cx - R} {cy} Z"
    top, bot, half_w = 50, 206, 21
    c = (bot - top) / 2
    rr = (c * c + half_w * half_w) / (2 * half_w)
    slit = (f"M{cx} {top} A{f(rr)} {f(rr)} 0 0 1 {cx} {bot} "
            f"A{f(rr)} {f(rr)} 0 0 1 {cx} {top} Z")
    return [("evenodd", disc + " " + slit)]

def symbol_c():
    """Daybreak: a half-sun on the horizon with two rays that double as cat ears peeking over."""
    cx, cy, R = 128, 194, 90
    dome = f"M{cx - R} {cy} A{R} {R} 0 0 1 {cx + R} {cy} Z"
    paths = [dome]
    # ears: outer edge vertical, inner edge exactly 45°, base on a concentric arc r_in (gap 24 to the dome)
    r_in, ax, ay = 114, 58, 34
    yb = cy - math.sqrt(r_in ** 2 - (cx - ax) ** 2)          # outer edge meets arc
    t = ((cx - ax + cy - ay) - math.sqrt((cx - ax + cy - ay) ** 2 - 2 * ((cx - ax) ** 2 + (cy - ay) ** 2 - r_in ** 2))) / 2
    ix, iy = ax + t, ay + t                                    # inner 45° edge meets arc
    for sgn in (1, -1):
        X = lambda x: x if sgn == 1 else 2 * cx - x
        sweep = 1 if sgn == 1 else 0
        paths.append(f"M{f(X(ax))} {ay} L{f(X(ix))} {f(iy)} A{r_in} {r_in} 0 0 {1 - sweep} {f(X(ax))} {f(yb)} Z")
    return [("nonzero", " ".join(paths))]

SYMBOLS = {"a": symbol_a, "b": symbol_b, "c": symbol_c}
TITLES = {"a": "Lumina — Ear L", "b": "Lumina — Cat's Eye", "c": "Lumina — Daybreak"}

# ---------------------------------------------------------------- wordmark (monoline geometric)
W = 20          # stroke weight (design units)
XH = 72         # x-height
CAP = 100       # cap height

def wordmark_strokes():
    """Return (list of (d, linejoin)) in design units, baseline y=0, x from 0. And total width."""
    h = W / 2
    s = []
    x = 0
    # L
    s.append(f"M{x + h} {-CAP} V{-h} H{x + 62}")
    x = 62 + 13
    # u
    a = x + h
    s.append(f"M{a} {-XH} V{-36} A26 26 0 0 0 {a + 52} {-36}")
    s.append(f"M{a + 52} {-XH} V0")
    x = a + 52 + h + 22
    # m
    b = x + h
    s.append(f"M{b} {-XH} V0")
    s.append(f"M{b} {-40} A22 22 0 0 1 {b + 44} {-40} V0")
    s.append(f"M{b + 44} {-40} A22 22 0 0 1 {b + 88} {-40} V0")
    x = b + 88 + h + 22
    # i
    c = x + h
    s.append(f"M{c} {-XH} V0")
    dot = ("circle", c, -94, 11)
    x = c + h + 22
    # n
    d = x + h
    s.append(f"M{d} {-XH} V0")
    s.append(f"M{d} {-36} A26 26 0 0 1 {d + 52} {-36} V0")
    x = d + 52 + h + 18
    # a (single storey): bowl + stem
    rr = 27
    ecx = x + h + rr
    s.append(f"M{ecx - rr} {-36} A{rr} 27 0 1 1 {ecx + rr} {-36} A{rr} 27 0 1 1 {ecx - rr} {-36} Z")
    s.append(f"M{ecx + rr} {-XH} V0")
    width = ecx + rr + h
    return s, dot, width

def tpath(d, sc, tx, ty):
    """Uniformly scale+translate an absolute-command path (M L H V A C Q Z)."""
    toks = re.findall(r"[MLHVACQZmlhvacqz]|-?\d*\.?\d+(?:e-?\d+)?", d)
    out, i, cmd = [], 0, None
    while i < len(toks):
        t = toks[i]
        if t.isalpha():
            cmd = t; out.append(t); i += 1
            if t in "Zz":
                continue
        n = {"M": 2, "L": 2, "H": 1, "V": 1, "A": 7, "C": 6, "Q": 4}[cmd]
        v = [float(x) for x in toks[i:i + n]]; i += n
        if cmd in "MLCQ":
            v = [(x * sc + tx) if j % 2 == 0 else (x * sc + ty) for j, x in enumerate(v)]
        elif cmd == "H":
            v = [v[0] * sc + tx]
        elif cmd == "V":
            v = [v[0] * sc + ty]
        elif cmd == "A":
            v = [v[0] * sc, v[1] * sc, v[2], v[3], v[4], v[5] * sc + tx, v[6] * sc + ty]
        out.append(" ".join(f(x) for x in v))
    return " ".join(out)

def outline(svg_text):
    """Expand strokes + union via Inkscape; return combined path d."""
    with tempfile.TemporaryDirectory() as td:
        src, dst = os.path.join(td, "in.svg"), os.path.join(td, "out.svg")
        open(src, "w").write(svg_text)
        subprocess.run(["inkscape", src, "--actions",
                        f"select-all:all;object-stroke-to-path;object-to-path;path-union;"
                        f"export-plain-svg;export-filename:{dst};export-do"],
                       check=True, capture_output=True)
        out = open(dst).read()
    assert "transform" not in out, "unexpected transform in inkscape output"
    ds = re.findall(r'\sd="([^"]+)"', out)
    d = " ".join(ds)
    return re.sub(r"-?\d+\.\d+", lambda m: f(float(m.group())), d)

def lockup(key):
    sym = SYMBOLS[key]()
    strokes, dot, ww = wordmark_strokes()
    # layout: symbol scaled 0.75 into 192x192 at (0,32); wordmark cap height 104
    ss, sy = 0.75, 32
    x0 = {"a": 50, "b": 24, "c": 38}[key]
    sx = 24 - x0 * ss
    k = 1.04
    gap = 28
    x1 = {"a": 206, "b": 232, "c": 218}[key]
    wx = sx + x1 * ss + gap
    base = 128 + CAP * k / 2
    parts = []
    for rule, d in sym:
        parts.append(f'<path fill-rule="{rule}" d="{tpath(d, ss, sx, sy)}"/>')
    for d in strokes:
        parts.append(f'<path fill="none" stroke="#000" stroke-width="{f(W * k)}" stroke-linejoin="miter" '
                     f'stroke-linecap="butt" d="{tpath(d, k, wx, base)}"/>')
    _, cxd, cyd, rd = dot
    parts.append(f'<circle cx="{f(wx + cxd * k)}" cy="{f(base + cyd * k)}" r="{f(rd * k)}"/>')
    total_w = math.ceil(wx + ww * k + 24)
    raw = (f'<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 {total_w} 256" width="{total_w}" height="256">'
           + "".join(parts) + "</svg>")
    d = outline(raw)
    return total_w, d

def write_symbol(key):
    body = "".join(f'<path fill="#000" fill-rule="{r}" d="{d}"/>' for r, d in SYMBOLS[key]())
    svg = (f'<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 256 256" width="256" height="256" '
           f'role="img" aria-labelledby="title"><title id="title">{TITLES[key]} symbol</title>{body}</svg>\n')
    p = os.path.join(OUT, f"concept-{key}-symbol-{VER}.svg")
    open(p, "w").write(svg)
    return p

def write_lockup(key):
    w, d = lockup(key)
    svg = (f'<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 {w} 256" width="{w}" height="256" '
           f'role="img" aria-labelledby="title"><title id="title">{TITLES[key]} horizontal lockup</title>'
           f'<path fill="#000" d="{d}"/></svg>\n')
    p = os.path.join(OUT, f"concept-{key}-lockup-{VER}.svg")
    open(p, "w").write(svg)
    return p

if __name__ == "__main__":
    for k in SYMBOLS:
        print(write_symbol(k))
        print(write_lockup(k))
