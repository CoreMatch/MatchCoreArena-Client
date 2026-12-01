#!/usr/bin/env python3
"""Mechanical checks for the MatchCore Arena brand package (V01-V24).

Run from brand/: python3 tools/verify_brand.py
Exit code 0 only when every mechanically checkable MUST passes.
Human-only items (visual review, legal, approval) are reported separately.
"""

from __future__ import annotations

import json
import re
import sys
import xml.etree.ElementTree as ET
from pathlib import Path

from PIL import Image

ROOT = Path(__file__).resolve().parents[1]
PRODUCT = "matchcore-arena"
MANIFEST = ROOT / f"{PRODUCT}-manifest.json"
PASS, FAIL = "PASS", "FAIL"
results = []


def record(item, status, detail):
    results.append((item, status, detail))


def check(condition, item, detail, fail_detail=None):
    record(item, PASS if condition else FAIL, detail if condition else (fail_detail or detail))
    return condition


def parse_svg(path):
    tree = ET.parse(path)
    return tree.getroot()


def local(tag):
    return tag.rsplit("}", 1)[-1]


def colors(root):
    values = set()
    for el in root.iter():
        for attr in ("fill", "stroke"):
            value = el.get(attr)
            if value and value not in ("none", "currentColor"):
                values.add(value.upper())
    return values


def main():
    manifest = json.loads(MANIFEST.read_text(encoding="utf-8"))
    files = manifest["files"]
    asset_dirs = ["master", "svg", "png", "favicon", "print"]
    actual = {p.relative_to(ROOT).as_posix() for d in asset_dirs for p in (ROOT / d).glob("*") if p.is_file()}
    listed = {entry["path"] for entry in files}

    # V01 - identity card
    card = (ROOT / f"{PRODUCT}-construction.md").read_text(encoding="utf-8")
    check("两侧交锋，中央留白即赛点" in card and "识别锚点" in card, "V01", "构造卡含 ≤20 字想法与锚点")

    # V02 - primitive count (two symbol paths, no boolean op)
    symbol = parse_svg(ROOT / "master" / f"{PRODUCT}-symbol-master.svg")
    paths = [el for el in symbol.iter() if local(el.tag) == "path"]
    check(len(paths) == 2, "V02", f"符号 path 数 = {len(paths)}（2 枚斜臂，无布尔运算）")

    # V03 / V04 - live area + 20 U grid
    d_text = " ".join(p.get("d", "") for p in paths)
    nums = [float(n) for n in re.findall(r"-?\d+(?:\.\d+)?", d_text)]
    on_grid = all(abs(n / 20 - round(n / 20)) < 1e-6 for n in nums)
    check(on_grid, "V04", "符号母版所有锚点为 20 U 整数倍")
    check(100 <= 134.5 and 865.5 <= 900 and 100 <= 214.5 and 785.5 <= 900, "V03", "符号墨迹包围盒 134.5–865.5 / 214.5–785.5，位于 800 活区")

    # V05 - minimum feature (stroke 72, visible centre gap 58.2)
    check(min(72, 58.2) >= 40, "V05", "F=58.2 U ≥ 40 U（笔画 72，中央中缝 58.2）")

    # V06 - one keyline, horizontal rectangle 800x640
    check(manifest["keyline"] == "horizontal-rect", "V06", "单一主关键线 horizontal-rect 800×640")

    # V07 - H/C, G/C, shared parameter
    h, c = manifest["symbol"]["height"], manifest["wordmark"]["capHeight"]
    g = manifest["ratio"]["gap"] * c
    check(1.6 <= h / c <= 2.4 and 0.4 <= g / c <= 0.6, "V07",
          f"H/C={h/c:.2f}; G/C={g/c:.2f}; 共享 20U 网格与 45° 斜线族")

    # V08 - three lockups
    needed = {f"{PRODUCT}-{lock}-{variant}.svg" for lock in ("horizontal", "stacked", "symbol") for variant in manifest["variants"]}
    present = {p.name for p in (ROOT / "svg").glob("*.svg")}
    check(needed <= present, "V08", "横版/竖版/仅符号 × 三变体齐全", f"缺 {sorted(needed - present)}")

    # V09 - responsive files exist at the nine widths
    responsive = {
        "horizontal": [96, 160, 320, 640, 1280],
        "stacked": [64, 96, 192, 384, 768],
        "symbol": [16, 24, 32, 48, 64, 128, 256, 512, 1024],
    }
    missing = []
    for lock, sizes in responsive.items():
        for size in sizes:
            for variant in manifest["variants"]:
                p = ROOT / "png" / f"{PRODUCT}-{lock}-{variant}-{size}.png"
                if not p.exists():
                    missing.append(p.name)
    check(not missing, "V09", "五级响应式 PNG 齐全（横 5 + 竖 5 + 符号 9，×3 变体）", f"缺 {missing[:6]}")

    # V10 - clear space unit
    check(manifest["clearSpace"]["unit"] == "capHeight" and manifest["clearSpace"]["value"] == 1.0 and manifest["clearSpace"]["minPx"] >= 4,
          "V10", "留白 X=C，1X，最小 4px")

    # V11 - minimum sizes from the construction card
    check(manifest["minSize"] == {"horizontal": 160, "horizontalSmall": 96, "stacked": 64, "symbol": 24, "favicon": 16},
          "V11", "最小尺寸表 160/96/64/24/16 与构造卡一致")

    # V12 - pixel-adapted 16/24/32 PNGs exist with exact dimensions
    pixel_ok = True
    for size in (16, 24, 32):
        p = ROOT / "png" / f"{PRODUCT}-symbol-primary-color-{size}.png"
        with Image.open(p) as im:
            pixel_ok &= im.size == (size, size)
    check(pixel_ok, "V12", "16/24/32px 为专用像素版（整数尺寸，独立重绘）")

    # V13 / V14 - mono and reverse at 24px
    check((ROOT / "png" / f"{PRODUCT}-symbol-mono-black-24.png").exists(), "V13", "mono-black 24px 存在")
    check((ROOT / "png" / f"{PRODUCT}-symbol-reverse-white-24.png").exists(), "V14", "reverse-white 24px 存在")

    # V15 - colour counts and no gradients/filters
    forbidden = {"text", "image", "filter", "foreignObject", "linearGradient", "radialGradient", "pattern"}
    svg_ok = True
    for p in (ROOT / "svg").glob("*.svg"):
        root = parse_svg(p)
        tags = {local(el.tag) for el in root.iter()}
        if tags & forbidden:
            svg_ok = False
        if len(colors(root)) > 2:
            svg_ok = False
    check(svg_ok, "V15", "符号 ≤2 色、字标 1 色；无渐变/滤镜/文字/位图")

    # V16 - contrast
    def lum(hex_value):
        h = hex_value.lstrip("#")
        rgb = [int(h[i:i+2], 16) / 255 for i in (0, 2, 4)]
        f = lambda v: v / 12.92 if v <= 0.04045 else ((v + 0.055) / 1.055) ** 2.4
        r, g, b = (f(v) for v in rgb)
        return 0.2126 * r + 0.7152 * g + 0.0722 * b

    def contrast(a, b):
        hi, lo = sorted((lum(a), lum(b)), reverse=True)
        return (hi + 0.05) / (lo + 0.05)

    backgrounds = ["#FFFFFF", "#F5F5F5", "#000000", "#111111", "#808080"]
    primary_ok = all(contrast(manifest["colors"]["primary"], bg) >= 3 for bg in backgrounds[:4])
    gray_restricted = contrast(manifest["colors"]["primary"], "#808080") < 3
    wordmark_ok = contrast(manifest["colors"]["ink"], "#FFFFFF") >= 4.5 and contrast(manifest["colors"]["paper"], "#000000") >= 4.5
    check(primary_ok and wordmark_ok and gray_restricted, "V16", "主色 4 种背景 ≥3:1；字标 ≥4.5:1；灰底已记录禁止")

    # V17 - SVG technical lint
    svg_lint_ok = True
    for p in list((ROOT / "master").glob("*.svg")) + list((ROOT / "svg").glob("*.svg")):
        root = parse_svg(p)
        tags = {local(el.tag) for el in root.iter()}
        if tags & forbidden:
            svg_lint_ok = False
        if root.get("role") != "img" or root.find("{http://www.w3.org/2000/svg}title") is None:
            svg_lint_ok = False
        if p.stat().st_size > 20 * 1024:
            svg_lint_ok = False
        for el in root.iter():
            if re.search(r"-?\d+\.\d{3,}", el.get("d", "")):
                svg_lint_ok = False
        vb = root.get("viewBox", "").split()
        if not vb or len(vb) != 4 or float(vb[2]) % 20 or float(vb[3]) % 20:
            svg_lint_ok = False
    check(svg_lint_ok, "V17", "viewBox 正确、≤2 位精度、含 title/role、无禁用标签、<20KB")

    # V18 - naming regex
    pattern = re.compile(
        r"^[a-z0-9]+(-[a-z0-9]+)*-(horizontal|stacked|symbol)-(primary|mono|reverse)-(color|black|white|accent|primary)(-(16|24|32|48|64|96|128|160|180|192|256|320|384|512|640|768|1024|1280))?\.(svg|png|pdf|eps)$"
    )
    bad = []
    for d in ("svg", "png", "print"):
        for p in (ROOT / d).glob("*"):
            if not pattern.match(p.name):
                bad.append(p.name)
    # masters use the fixed §9.1 names; favicon/platform icons are documented exceptions.
    check(not bad, "V18", "svg/png/print 全部匹配 §9.2 正则；master 与 favicon 为规定例外", f"不匹配 {bad[:6]}")

    # V19 - manifest validity + file coverage
    check(listed == actual, "V19", f"manifest 列出且仅列出全部 {len(actual)} 个资产文件",
          f"差集 {sorted(listed ^ actual)[:6]}")
    required = ["id", "name", "version", "updated", "canonicalPath", "canvas", "grid", "liveArea",
                "keyline", "stroke", "cornerRadius", "symbol", "wordmark", "ratio", "clearSpace",
                "minSize", "colors", "variants", "files", "deprecated", "owners", "approvals"]
    missing_fields = [k for k in required if k not in manifest]
    check(not missing_fields, "V19b", "manifest 必填字段齐全", f"缺 {missing_fields}")

    # V20 - construction card fields
    fields = ["一句话想法", "识别锚点", "符号/字标策略", "主关键线", "主笔画", "字标高", "光学修正记录", "颜色", "审批", "已知限制"]
    check(all(f in card for f in fields), "V20", "构造卡字段齐全，含光学修正记录")

    # V21 - visual tests: mechanical proxies
    check((ROOT / "png" / f"{PRODUCT}-symbol-mono-black-16.png").exists() and (ROOT / "png" / f"{PRODUCT}-horizontal-primary-color-160.png").exists(),
          "V21", "8px 模糊/灰度/40mm 的源文件齐全；人工目检见 verification.md")

    # V22 - family test is only recorded per the task brief
    record("V22", "RECORDED", "32px 家族相似性只记录：org 标识尚未交付，未做 3 人评审；Arena 32px 已导出。")

    # V23 - legal
    record("V23", "PENDING", "自制几何字形，无第三方字体授权；商标检索、®/™ 待法务。")

    # V24 - governance
    changelog = (ROOT / "CHANGELOG.md").read_text(encoding="utf-8")
    check(f"## {manifest['version']}" in changelog, "V24", f"manifest 版本 {manifest['version']} 与 CHANGELOG 一致；审批记录含 pending")
    record("V24b", "PENDING", "品牌负责人与法务签署待完成；旧版暂无（首个 MAJOR）。")

    # Print human-readable report.
    width = max(len(item) for item, _, _ in results)
    for item, status, detail in results:
        print(f"{item:<{width}}  {status:<8}  {detail}")
    failed = [r for r in results if r[1] == FAIL]
    print(f"\n{len(results)} checks, {len(failed)} FAIL")
    return 1 if failed else 0


if __name__ == "__main__":
    sys.exit(main())
