#!/usr/bin/env python3
"""Print an SVG as an ASCII bitmap (vision fallback). usage: ascii.py file.svg COLS [ROWS]"""
import subprocess, sys
svg, cols = sys.argv[1], int(sys.argv[2])
rows = int(sys.argv[3]) if len(sys.argv) > 3 else None
geo = f"{cols}x{rows}!" if rows else f"{cols}x"
raw = subprocess.run(["magick", "-background", "white", "-density", "300", svg, "-flatten",
                      "-resize", geo, "-colorspace", "gray", "-depth", "8", "gray:-"],
                     capture_output=True, check=True).stdout
h = len(raw) // cols
ramp = " .:-=+*#%@"
for y in range(h):
    print("".join(ramp[min(9, (255 - raw[y * cols + x]) * 10 // 256)] for x in range(cols)))
