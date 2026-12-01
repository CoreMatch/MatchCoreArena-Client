#!/usr/bin/env python3
"""MatchCore Arena logo asset generator.

Single source of truth for the Arena brand package. Every SVG/PNG favicon and
print asset in brand/ is generated from the geometry in this file.

Construction summary (see ../matchcore-arena-construction.md):
  canvas 1000x1000 U, grid 20 U, live area 800x800 U
  symbol: two mirrored chevrons, stroke 72 U, miter joins, butt caps
  wordmark: custom geometric caps, cap height 240 U, stroke 40 U
  keyline: horizontal rectangle 800x640 U
  primary: #E94560, ink: #0A0C10, paper: #E9EDF3

Requires: Python 3, cairosvg, Pillow, ImageMagick (convert, for ICO only).
"""

from __future__ import annotations

import hashlib
import json
import math
import re
import subprocess
from pathlib import Path

import cairosvg
from PIL import Image

ROOT = Path(__file__).resolve().parents[1]
PRODUCT = "matchcore-arena"
PRODUCT_NAME = "MatchCore Arena"

PRIMARY = "#E94560"
INK = "#0A0C10"
PAPER = "#E9EDF3"

CANVAS = 1000
LIVE = 800
GRID = 20
STROKE = 72
CORNER = 0
CAP = 240
GAP = 120          # G = 0.5C
STACK_GAP = 96     # Gs = 0.4C
LOCK_HEIGHT = 480  # H = 2.0C

# Symbol centre lines (20 U grid). The visual bbox below includes stroke.
SYMBOL_LINES = [
    [(160, 240), (420, 500), (160, 760)],
    [(840, 240), (580, 500), (840, 760)],
]
SYMBOL_STROKE = STROKE
# Outer visual bounds of the stroked symbol (45-degree arms, miter tips).
SYM_X0, SYM_Y0, SYM_X1, SYM_Y1 = 134.5, 214.5, 865.5, 785.5
SYM_W = SYM_X1 - SYM_X0            # 731.0
SYM_H = SYM_Y1 - SYM_Y0            # 571.0
LOCK_SCALE = LOCK_HEIGHT / SYM_H   # 0.8406
LOCK_SYM_W = SYM_W * LOCK_SCALE    # 614.5
WORD_W = 1320

# Custom geometric caps. Each entry is (advance, [centre lines]).
# All anchors are 20 U multiples. Stroke 40 U, bevel joins, butt caps.
GLYPHS = {
    "A": (280, [
        [(20, 220), (120, 20), (160, 20), (260, 220)],
        [(60, 160), (220, 160)],
        [(20, 220), (20, 240)],
        [(260, 220), (260, 240)],
    ]),
    "R": (260, [
        [(20, 0), (20, 240)],
        [(20, 20), (140, 20), (180, 60), (180, 100), (140, 140), (20, 140)],
        [(120, 140), (240, 220)],
        [(240, 220), (240, 240)],
    ]),
    "E": (240, [
        [(20, 0), (20, 240)],
        [(20, 20), (220, 20)],
        [(20, 120), (180, 120)],
        [(20, 220), (220, 220)],
    ]),
    "N": (260, [
        [(20, 0), (20, 240)],
        [(240, 0), (240, 240)],
        [(20, 20), (240, 220)],
    ]),
}
WORDMARK = "ARENA"
WORD_STROKE = 40

VARIANTS = ["primary-color", "mono-black", "reverse-white"]
SYMBOL_SIZES = [16, 24, 32, 48, 64, 128, 256, 512, 1024]
HORIZONTAL_SIZES = [96, 160, 320, 640, 1280]
STACKED_SIZES = [64, 96, 192, 384, 768]

PIXEL = {
    16: {"size": 16, "stroke": 2, "left": [(3, 5), (6, 8), (3, 11)], "right": [(13, 5), (10, 8), (13, 11)]},
    24: {"size": 24, "stroke": 2, "left": [(4, 7), (9, 12), (4, 17)], "right": [(20, 7), (15, 12), (20, 17)]},
    32: {"size": 32, "stroke": 3, "left": [(6, 9), (12, 16), (6, 23)], "right": [(26, 9), (20, 12), (26, 23)]},
}


def fmt(value: float) -> str:
    text = f"{value:.2f}".rstrip("0").rstrip(".")
    return text if text else "0"


def path_d(points):
    head, *tail = points
    return "M " + " L ".join(f"{fmt(x)} {fmt(y)}" for x, y in [head, *tail])


def svg_doc(width, height, body, title, extra=""):
    return (
        f'<svg xmlns="http://www.w3.org/2000/svg" width="{width}" height="{height}" '
        f'viewBox="0 0 {width} {height}" role="img" aria-label="{PRODUCT_NAME}"{extra}>\n'
        f"  <title>{title}</title>\n"
        f"{body}\n"
        f"</svg>\n"
    )


def symbol_body(color, stroke=STROKE, linejoin="miter", linecap="butt"):
    parts = []
    for line in SYMBOL_LINES:
        parts.append(
            f'  <path d="{path_d(line)}" fill="none" stroke="{color}" '
            f'stroke-width="{fmt(stroke)}" stroke-linecap="{linecap}" '
            f'stroke-linejoin="{linejoin}" stroke-miterlimit="10"/>'
        )
    return "\n".join(parts)


def wordmark_paths(origin_x, origin_y):
    paths = []
    x = 0
    for char in WORDMARK:
        advance, lines = GLYPHS[char]
        for line in lines:
            paths.append([(origin_x + x + px, origin_y + py) for px, py in line])
        x += advance
    return paths, x


def wordmark_body(color, origin_x, origin_y):
    paths, _ = wordmark_paths(origin_x, origin_y)
    return "\n".join(
        f'  <path d="{path_d(line)}" fill="none" stroke="{color}" '
        f'stroke-width="{WORD_STROKE}" stroke-linecap="butt" '
        f'stroke-linejoin="bevel"/>'
        for line in paths
    )


def flatten_symbol(offset_x, offset_y, scale=LOCK_SCALE):
    paths = []
    for line in SYMBOL_LINES:
        paths.append([
            ((x - SYM_X0) * scale + offset_x, (y - SYM_Y0) * scale + offset_y)
            for x, y in line
        ])
    return paths


def lockup_geometry(kind):
    if kind == "horizontal":
        content = LOCK_SYM_W + GAP + WORD_W
        width = math.ceil(content / GRID) * GRID
        height = LOCK_HEIGHT
        pad_x = (width - content) / 2
        sym_x = pad_x
        sym_y = 0.0
        word_x = pad_x + LOCK_SYM_W + GAP
        word_y = (height - CAP) / 2
    elif kind == "stacked":
        width = math.ceil(max(LOCK_SYM_W, WORD_W) / GRID) * GRID
        content_h = LOCK_HEIGHT + STACK_GAP + CAP
        height = math.ceil(content_h / GRID) * GRID
        pad_y = (height - content_h) / 2
        sym_x = (width - LOCK_SYM_W) / 2
        sym_y = pad_y
        word_x = 0.0
        word_y = pad_y + LOCK_HEIGHT + STACK_GAP
    else:
        raise ValueError(kind)
    return width, height, sym_x, sym_y, word_x, word_y


def lockup_svg(kind, sym_color, word_color):
    width, height, sym_x, sym_y, word_x, word_y = lockup_geometry(kind)
    sym_paths = flatten_symbol(sym_x, sym_y)
    sym_stroke = STROKE * LOCK_SCALE
    body = []
    for line in sym_paths:
        body.append(
            f'  <path d="{path_d(line)}" fill="none" stroke="{sym_color}" '
            f'stroke-width="{fmt(sym_stroke)}" stroke-linecap="butt" '
            f'stroke-linejoin="miter" stroke-miterlimit="10"/>'
        )
    body.append(wordmark_body(word_color, word_x, word_y))
    return svg_doc(width, height, "\n".join(body), f"{PRODUCT_NAME} {kind}")


def pixel_svg(size, color):
    spec = PIXEL[size]
    s = spec["size"]
    body = []
    for line in (spec["left"], spec["right"]):
        body.append(
            f'  <path d="{path_d(line)}" fill="none" stroke="{color}" '
            f'stroke-width="{spec["stroke"]}" stroke-linecap="butt" '
            f'stroke-linejoin="miter" stroke-miterlimit="10"/>'
        )
    return svg_doc(s, s, "\n".join(body), f"{PRODUCT_NAME} symbol {size}px",
                   extra=' shape-rendering="crispEdges"')


def appicon_svg(size, background, color, ratio=0.60):
    target_w = size * ratio
    scale = target_w / SYM_W
    target_h = SYM_H * scale
    offset_x = (size - target_w) / 2
    offset_y = (size - target_h) / 2
    sym_paths = flatten_symbol(offset_x, offset_y, scale=scale)
    body = [f'  <rect width="{size}" height="{size}" fill="{background}"/>']
    for line in sym_paths:
        body.append(
            f'  <path d="{path_d(line)}" fill="none" stroke="{color}" '
            f'stroke-width="{fmt(STROKE * scale)}" stroke-linecap="butt" '
            f'stroke-linejoin="miter" stroke-miterlimit="10"/>'
        )
    return svg_doc(size, size, "\n".join(body), f"{PRODUCT_NAME} app icon")


def write_svg(path, content):
    path.write_text(content, encoding="utf-8")


def render_png(svg_text, path, width, height):
    cairosvg.svg2png(
        bytestring=svg_text.encode("utf-8"),
        write_to=str(path),
        output_width=width,
        output_height=height,
    )


def variant_colors(variant):
    if variant == "primary-color":
        return PRIMARY, INK
    if variant == "mono-black":
        return INK, INK
    if variant == "reverse-white":
        return PAPER, PAPER
    raise ValueError(variant)


def generate_svgs():
    # Masters (primary-color).
    master_symbol = svg_doc(CANVAS, CANVAS, symbol_body(PRIMARY), f"{PRODUCT_NAME} symbol")
    master_horizontal = lockup_svg("horizontal", PRIMARY, INK)
    master_stacked = lockup_svg("stacked", PRIMARY, INK)
    write_svg(ROOT / "master" / f"{PRODUCT}-symbol-master.svg", master_symbol)
    write_svg(ROOT / "master" / f"{PRODUCT}-horizontal-master.svg", master_horizontal)
    write_svg(ROOT / "master" / f"{PRODUCT}-stacked-master.svg", master_stacked)

    for variant in VARIANTS:
        sym_color, word_color = variant_colors(variant)
        write_svg(
            ROOT / "svg" / f"{PRODUCT}-symbol-{variant}.svg",
            svg_doc(CANVAS, CANVAS, symbol_body(sym_color), f"{PRODUCT_NAME} symbol"),
        )
        write_svg(
            ROOT / "svg" / f"{PRODUCT}-horizontal-{variant}.svg",
            lockup_svg("horizontal", sym_color, word_color),
        )
        write_svg(
            ROOT / "svg" / f"{PRODUCT}-stacked-{variant}.svg",
            lockup_svg("stacked", sym_color, word_color),
        )


def generate_pngs():
    for variant in VARIANTS:
        sym_color, _ = variant_colors(variant)
        for size in SYMBOL_SIZES:
            if size in PIXEL:
                text = pixel_svg(size, sym_color)
            else:
                text = svg_doc(CANVAS, CANVAS, symbol_body(sym_color), f"{PRODUCT_NAME} symbol")
            render_png(text, ROOT / "png" / f"{PRODUCT}-symbol-{variant}-{size}.png", size, size)

        for kind, sizes in (("horizontal", HORIZONTAL_SIZES), ("stacked", STACKED_SIZES)):
            text = lockup_svg(kind, *variant_colors(variant))
            width, height, *_ = lockup_geometry(kind)
            for size in sizes:
                out_h = round(size * height / width)
                render_png(
                    text,
                    ROOT / "png" / f"{PRODUCT}-{kind}-{variant}-{size}.png",
                    size,
                    out_h,
                )


def generate_favicons():
    favicon_dir = ROOT / "favicon"
    # ICO frames: 16/32 pixel-adapted, 48 from the vector master.
    frames = []
    for size in (16, 32):
        path = favicon_dir / f"{PRODUCT}-favicon-{size}.png"
        render_png(pixel_svg(size, PRIMARY), path, size, size)
        frames.append(path)
    path48 = favicon_dir / f"{PRODUCT}-favicon-48.png"
    render_png(svg_doc(CANVAS, CANVAS, symbol_body(PRIMARY), f"{PRODUCT_NAME} symbol"), path48, 48, 48)
    frames.append(path48)
    subprocess.run(
        ["convert", *[str(p) for p in frames], str(favicon_dir / "favicon.ico")],
        check=True,
    )
    for p in frames:
        p.unlink()

    # apple-touch: opaque primary background, paper symbol.
    render_png(appicon_svg(180, PRIMARY, PAPER), favicon_dir / f"{PRODUCT}-appicon-180.png", 180, 180)

    # maskable: full-bleed near-black background, symbol inside the 80% safe circle.
    render_png(appicon_svg(192, INK, PRIMARY, ratio=0.55), favicon_dir / f"{PRODUCT}-maskable-192.png", 192, 192)
    render_png(appicon_svg(512, INK, PRIMARY, ratio=0.55), favicon_dir / f"{PRODUCT}-maskable-512.png", 512, 512)


def eps_path(paths, color, width, join):
    lines = [f"{color} setcmykcolor", f"{fmt(width)} setlinewidth", f"{join} setlinejoin", "0 setlinecap"]
    for line in paths:
        # Build moveto/lineto pairs explicitly.
        pts = " ".join(f"{fmt(x)} {fmt(y)}" for x, y in line)
        segments = pts.split(" ")
        out = f"{segments[0]} {segments[1]} moveto"
        for i in range(2, len(segments), 2):
            out += f" {segments[i]} {segments[i + 1]} lineto"
        lines.append("newpath " + out + " stroke")
    return "\n".join(lines)


def write_eps(name, width, height, body, title):
    eps = "\n".join([
        "%!PS-Adobe-3.0 EPSF-3.0",
        f"%%BoundingBox: 0 0 {width} {height}",
        f"%%HiResBoundingBox: 0 0 {width} {height}",
        f"%%Title: ({title})",
        "%%Creator: MatchCore Arena brand generator",
        "%%CreationDate: (2026-12-02)",
        "%%LanguageLevel: 2",
        "%%Pages: 1",
        "%%EndComments",
        "gsave",
        f"0 {height} translate",
        "1 -1 scale",
        *body,
        "grestore",
        "showpage",
        "%%EOF",
        "",
    ])
    (ROOT / "print" / name).write_text(eps, encoding="utf-8")


def generate_print():
    # PDF: vector, RGB (colour-managed CMYK/EPS provided separately).
    cairosvg.svg2pdf(
        bytestring=svg_doc(CANVAS, CANVAS, symbol_body(PRIMARY), f"{PRODUCT_NAME} symbol").encode(),
        write_to=str(ROOT / "print" / f"{PRODUCT}-symbol-primary-color.pdf"),
    )
    width, height, sym_x, sym_y, word_x, word_y = lockup_geometry("horizontal")
    cairosvg.svg2pdf(
        bytestring=lockup_svg("horizontal", PRIMARY, INK).encode(),
        write_to=str(ROOT / "print" / f"{PRODUCT}-horizontal-primary-color.pdf"),
    )

    # EPS: CMYK, vector. Symbol uses miter joins; wordmark uses bevel joins.
    primary_cmyk = "0.00 0.70 0.59 0.09"
    ink_cmyk = "0.00 0.00 0.00 1.00"

    # Symbol EPS on the 1000x1000 master canvas.
    write_eps(
        f"{PRODUCT}-symbol-primary-color.eps",
        CANVAS,
        CANVAS,
        [eps_path(SYMBOL_LINES, primary_cmyk, STROKE, "0")],
        f"{PRODUCT_NAME} symbol primary-color",
    )

    # Horizontal EPS: same geometry as the SVG lockup, CMYK.
    sym_paths = flatten_symbol(sym_x, sym_y)
    word_paths, _ = wordmark_paths(word_x, word_y)
    write_eps(
        f"{PRODUCT}-horizontal-primary-color.eps",
        width,
        height,
        [
            eps_path(sym_paths, primary_cmyk, STROKE * LOCK_SCALE, "0"),
            eps_path(word_paths, ink_cmyk, WORD_STROKE, "2"),
        ],
        f"{PRODUCT_NAME} horizontal primary-color",
    )


def sha256(path):
    h = hashlib.sha256()
    h.update(path.read_bytes())
    return h.hexdigest()


def classify(path):
    name = path.name
    size = None
    match = re.search(r"-(\d+)\.png$", name)
    if match:
        size = int(match.group(1))
    if "master/" in path.as_posix():
        lockup = next(k for k in ("horizontal", "stacked", "symbol") if f"-{k}-master" in name)
        return "svg", lockup, "primary-color", None
    if path.suffix == ".svg":
        lockup = next(k for k in ("horizontal", "stacked", "symbol") if f"-{k}-" in name)
        variant = next(v for v in VARIANTS if f"-{v}.svg" in name)
        return "svg", lockup, variant, None
    if path.suffix == ".png":
        if "-appicon-" in name or "-maskable-" in name:
            return "png", "symbol", "primary-color", size
        lockup = next(k for k in ("horizontal", "stacked", "symbol") if f"-{k}-" in name)
        variant = next(v for v in VARIANTS if f"-{v}-" in name)
        return "png", lockup, variant, size
    if path.suffix == ".pdf":
        lockup = next(k for k in ("horizontal", "stacked", "symbol") if f"-{k}-" in name)
        return "pdf", lockup, "primary-color", None
    if path.suffix == ".eps":
        lockup = next(k for k in ("horizontal", "stacked", "symbol") if f"-{k}-" in name)
        return "eps", lockup, "primary-color", None
    if path.suffix == ".ico":
        return "ico", "symbol", "primary-color", None
    raise ValueError(name)


def write_manifest():
    files = []
    for sub in ("master", "svg", "png", "favicon", "print"):
        for path in sorted((ROOT / sub).glob("*")):
            if not path.is_file():
                continue
            entry = {
                "path": f"{sub}/{path.name}",
                "type": classify(path)[0],
                "lockup": classify(path)[1],
                "variant": classify(path)[2],
                "sha256": sha256(path),
            }
            if classify(path)[3] is not None:
                entry["size"] = classify(path)[3]
            files.append(entry)

    manifest = {
        "id": PRODUCT,
        "name": PRODUCT_NAME,
        "version": "1.0.0",
        "updated": "2026-12-02",
        "canonicalPath": "matchcore/MatchCoreArena-Client/brand/",
        "canvas": CANVAS,
        "grid": GRID,
        "liveArea": LIVE,
        "keyline": "horizontal-rect",
        "stroke": STROKE,
        "cornerRadius": CORNER,
        "symbol": {"height": LOCK_HEIGHT, "width": round(LOCK_SYM_W, 1)},
        "wordmark": {"capHeight": CAP, "tracking": 0.0, "outlined": True, "text": WORDMARK},
        "ratio": {"symbolToCap": 2.0, "gap": 0.5},
        "clearSpace": {"unit": "capHeight", "value": 1.0, "minPx": 4},
        "minSize": {
            "horizontal": 160,
            "horizontalSmall": 96,
            "stacked": 64,
            "symbol": 24,
            "favicon": 16,
        },
        "colors": {
            "primary": PRIMARY,
            "ink": INK,
            "paper": PAPER,
            "accent": None,
        },
        "variants": VARIANTS,
        "files": files,
        "deprecated": False,
        "owners": {
            "product": PRODUCT_NAME,
            "design": "Arena brand track (this session)",
            "brand": "Pending",
            "legal": "Pending",
        },
        "approvals": [
            {"date": "2026-12-02", "role": "design", "result": "self-checked"},
            {"date": "2026-12-02", "role": "brand", "result": "pending"},
            {"date": "2026-12-02", "role": "legal", "result": "pending"},
        ],
        "brandArchitecture": {
            "parent": "MatchCore (org track)",
            "child": "MatchCore Arena",
            "wordmarkScope": "ARENA",
            "note": "Mother brand MatchCore is carried by the org identity; side by side the two read as MatchCore Arena.",
        },
    }
    (ROOT / f"{PRODUCT}-manifest.json").write_text(
        json.dumps(manifest, ensure_ascii=False, indent=2) + "\n", encoding="utf-8"
    )


def generate_preview(output):
    """Contact sheet for human review (not a delivered asset)."""
    tiles = []
    # 1000px masters on light / dark.
    for bg, color, label in ((("#FFFFFF"), PRIMARY, "light"), (INK, PRIMARY, "dark")):
        svg = (
            f'<svg xmlns="http://www.w3.org/2000/svg" width="1000" height="1000" viewBox="0 0 1000 1000">'
            f'<rect width="1000" height="1000" fill="{bg}"/>'
            f"{symbol_body(color)}</svg>"
        )
        p = Path(output).with_name(f"symbol-{label}.png")
        render_png(svg, p, 500, 500)
        tiles.append((p, "symbol " + label))
    # Lockups.
    for kind in ("horizontal", "stacked"):
        svg = lockup_svg(kind, PRIMARY, INK)
        p = Path(output).with_name(f"{kind}.png")
        width, height, *_ = lockup_geometry(kind)
        render_png(svg, p, min(width, 1000), round(min(width, 1000) * height / width))
        tiles.append((p, kind))
    # 32/24/16 pixel-adapted, nearest-upscaled for inspection.
    for size in (32, 24, 16):
        p = Path(output).with_name(f"pixel-{size}.png")
        render_png(pixel_svg(size, PRIMARY), p, size, size)
        tiles.append((p, f"{size}px"))

    images = [(Image.open(p).convert("RGBA"), label) for p, label in tiles]
    pad = 24
    width = sum(im.width for im, _ in images) + pad * (len(images) + 1)
    height = max(im.height for im, _ in images) + 2 * pad
    sheet = Image.new("RGBA", (width, height), (245, 245, 245, 255))
    x = pad
    for im, _ in images:
        sheet.alpha_composite(im, (x, pad))
        x += im.width + pad
    sheet.convert("RGB").save(output)


def main():
    generate_svgs()
    generate_pngs()
    generate_favicons()
    generate_print()
    write_manifest()
    generate_preview("/tmp/matchcore-arena-preview.png")
    print("generated", PRODUCT)


if __name__ == "__main__":
    main()
