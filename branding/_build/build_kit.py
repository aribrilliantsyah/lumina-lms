#!/usr/bin/env python3
"""Build the Lumina colour kit from the approved concept A (Ear L) geometry."""
import os
import re

HERE = os.path.dirname(os.path.abspath(__file__))
OUT = os.path.join(HERE, "..")  # branding/
SRC = os.path.join(HERE, "..", "concepts", "concept-a-lockup.svg")

# Palette: indigo = calm/trust, amber = light (lumina). Flat colours only.
INDIGO = "#4338CA"       # primary (L, tile)
INDIGO_LIGHT = "#A5B4FC" # L on dark backgrounds
AMBER = "#F59E0B"        # light disc, i-dot
AMBER_DARK_BG = "#FBBF24"
INK = "#1E1B4B"          # wordmark on light (deep indigo-black)
INK_DARK_BG = "#F5F5F7"  # wordmark on dark

L_PATH = "M50 36 L102 88 L102 164 L206 164 L206 216 L50 216 Z"
DISC = (162, 104, 26)  # cx, cy, r in the 256 symbol grid


def svg(view, body, title):
    return (f'<svg xmlns="http://www.w3.org/2000/svg" viewBox="{view}" role="img" aria-labelledby="t">'
            f'<title id="t">{title}</title>{body}</svg>\n')


def circle(cx, cy, r, fill):
    return f'<circle cx="{cx}" cy="{cy}" r="{r}" fill="{fill}"/>'


def symbol(l_fill, disc_fill, title="Lumina"):
    cx, cy, r = DISC
    return svg("0 0 256 256", f'<path fill="{l_fill}" d="{L_PATH}"/>' + circle(cx, cy, r, disc_fill), title)


def tile(bg, l_fill, disc_fill, radius=56, scale=0.62, title="Lumina app icon"):
    """Mark on a rounded-square tile; scale keeps it inside the maskable safe zone when radius=0."""
    # optical centre: mark bbox is x50..206, y36..216 -> centre (128,126)
    tx = 128 - 128 * scale
    ty = 128 - 126 * scale - 4 * scale
    cx, cy, r = DISC
    g = (f'<g transform="translate({tx:.2f} {ty:.2f}) scale({scale})">'
         f'<path fill="{l_fill}" d="{L_PATH}"/>{circle(cx, cy, r, disc_fill)}</g>')
    rect = f'<rect width="256" height="256" rx="{radius}" fill="{bg}"/>'
    return svg("0 0 256 256", rect + g, title)


def lockup(l_fill, disc_fill, word_fill, dot_fill, title="Lumina"):
    raw = open(SRC).read()
    view = re.search(r'viewBox="([^"]+)"', raw).group(1)
    d = re.search(r' d="([^"]+)"', raw).group(1)
    subs = [s.strip() + " z" for s in d.split("z") if s.strip()]
    sym_l, sym_disc, idot, word = [], [], [], []
    for s in subs:
        x, y = map(float, re.match(r"M\s*([\d.]+)\s+([\d.]+)", s).groups())
        if s.startswith("M 24 59"):
            sym_l.append(s)
        elif " A 19.5" in s and x < 150:
            sym_disc.append(s)
        elif " A 11.44" in s:
            idot.append(s)
        else:
            word.append(s)
    assert sym_l and sym_disc and idot and word, (len(sym_l), len(sym_disc), len(idot), len(word))
    body = (f'<path fill="{l_fill}" d="{" ".join(sym_l)}"/>'
            f'<path fill="{disc_fill}" d="{" ".join(sym_disc)}"/>'
            f'<path fill="{word_fill}" d="{" ".join(word)}"/>'
            f'<path fill="{dot_fill}" d="{" ".join(idot)}"/>')
    return svg(view, body, title)


def write(name, content):
    p = os.path.join(OUT, name)
    with open(p, "w") as f:
        f.write(content)
    print("wrote", os.path.relpath(p, OUT))


if __name__ == "__main__":
    write("lumina-symbol.svg", symbol(INDIGO, AMBER))
    write("lumina-symbol-dark.svg", symbol(INDIGO_LIGHT, AMBER_DARK_BG, "Lumina (on dark)"))
    write("lumina-symbol-black.svg", symbol("#000000", "#000000", "Lumina (one colour)"))
    write("lumina-symbol-white.svg", symbol("#FFFFFF", "#FFFFFF", "Lumina (one colour, reversed)"))
    write("lumina-lockup.svg", lockup(INDIGO, AMBER, INK, AMBER))
    write("lumina-lockup-dark.svg", lockup(INDIGO_LIGHT, AMBER_DARK_BG, INK_DARK_BG, AMBER_DARK_BG, "Lumina (on dark)"))
    write("lumina-lockup-black.svg", lockup("#000", "#000", "#000", "#000", "Lumina (one colour)"))
    write("lumina-app-icon.svg", tile(INDIGO, "#FFFFFF", AMBER_DARK_BG))
    write("lumina-maskable.svg", tile(INDIGO, "#FFFFFF", AMBER_DARK_BG, radius=0, scale=0.5, title="Lumina maskable icon"))
    # favicon: tile with a larger mark so it holds at 16px
    write("lumina-favicon.svg", tile(INDIGO, "#FFFFFF", AMBER_DARK_BG, radius=44, scale=0.88, title="Lumina favicon"))
