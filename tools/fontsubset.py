#!/usr/bin/env python3
"""F-FNT-01: collect the charset for the projector font subset.

Sources:
  1. testdata/ir/*.degraded.json  — script, words[].text, elements[].text
  2. l1_render_test.go            — C01 inline harness (Text:/Script:/suffix strings)
  3. app/l0_case_library_test.go  — case library harness strings
  4. subtitle.go kinsoku tables   — lineHeadForbidden / lineTailForbidden
  5. Safety margin: ASCII 0x20-0x7E, U+3000-303F, U+FF00-FFEF, common symbols

Output: example/internal/video/app/assets/fonts/chars.txt (dedup, sorted)
plus a sha256 digest printed for the FONTS-README.

NOTE: changing this script's output changes chars.txt; per FONTS-README.md a
charset change requires rebuilding notosanssc-vf-subset.woff2 and regenerating
the golden frames that embed the font. Do not run unless that rollout is
intended.
"""
import glob
import hashlib
import io
import json
import os
import re
import sys

REPO = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
TESTDATA = os.path.join(REPO, "example", "internal", "video", "testdata")
APP = os.path.join(REPO, "example", "internal", "video", "app")
OUT_DIR = os.path.join(APP, "assets", "fonts")


def parse_go_string(lit):
    """Decode a Go string literal (interpreted or raw) without requiring a Go toolchain."""
    if lit.startswith("`"):
        return lit[1:-1]
    assert lit.startswith('"') and lit.endswith('"'), lit
    body = lit[1:-1]
    out = []
    i = 0
    simple = {
        "a": "\a", "b": "\b", "f": "\f", "n": "\n", "r": "\r",
        "t": "\t", "v": "\v", "\\": "\\", '"': '"', "'": "'",
    }
    while i < len(body):
        ch = body[i]
        if ch != "\\":
            out.append(ch)
            i += 1
            continue
        i += 1
        if i >= len(body):
            raise ValueError(f"dangling escape in {lit!r}")
        esc = body[i]
        if esc in simple:
            out.append(simple[esc])
            i += 1
        elif esc == "x":
            out.append(chr(int(body[i + 1:i + 3], 16)))
            i += 3
        elif esc == "u":
            out.append(chr(int(body[i + 1:i + 5], 16)))
            i += 5
        elif esc == "U":
            out.append(chr(int(body[i + 1:i + 9], 16)))
            i += 9
        elif esc in "01234567":
            out.append(chr(int(body[i:i + 3], 8)))
            i += 3
        else:
            out.append(esc)
            i += 1
    return "".join(out)


def collect():
    chars = set()

    def add(s):
        for ch in s:
            if ch in "\r\n\t":
                continue
            chars.add(ch)

    # 1. IR degraded json
    for p in glob.glob(os.path.join(TESTDATA, "ir", "*.degraded.json")):
        with open(p, encoding="utf-8") as fh:
            d = json.load(fh)
        add(d.get("script") or "")
        for w in d.get("words") or []:
            add(w.get("text") or "")
        for el in d.get("elements") or []:
            add(el.get("text") or "")

    # 2+3. Go harness string literals: quoted strings and raw strings, including
    # concatenated literals on the same field (`"a" + "b"`).
    go_files = [
        os.path.join(TESTDATA, "l1_render_test.go"),
        os.path.join(APP, "l0_case_library_test.go"),
    ]
    str_lit = r'"(?:[^"\\]|\\.)*"|`[^`]*`'
    field_re = re.compile(
        r'(?:Text|Script|suffix|lineHeadForbidden|lineTailForbidden)\s*[:=]\s*'
        r"(" + str_lit + r")(?:\s*\+\s*(" + str_lit + r"))*"
    )
    for p in go_files + [os.path.join(APP, "subtitle.go")]:
        with open(p, encoding="utf-8") as fh:
            src = fh.read()
        for m in field_re.finditer(src):
            # Re-scan the whole matched RHS for each literal segment.
            for lit in re.findall(str_lit, m.group(0)):
                add(parse_go_string(lit))

    # 4. Safety margin
    add("".join(chr(c) for c in range(0x20, 0x7F)))          # ASCII printable
    add("".join(chr(c) for c in range(0x3000, 0x3040)))      # CJK punctuation
    add("".join(chr(c) for c in range(0xFF00, 0xFFF0)))      # fullwidth forms
    # Common symbols used in slides/marketing copy that are not in the CJK
    # blocks (some are in GB2312 A1, some need explicit coverage).
    add("¥—…·λ⁴①②③•✓✔→←↑↓×÷°±©®≠≤≥")

    # 5. GB2312: rows A1-A9 (symbols, fullwidth, pinyin, Greek, Cyrillic, box
    # drawing, ...) plus hanzi rows B0-F7 (levels 1+2). The pre-2026-12-02
    # subset only carried harness strings; restricting GB2312 to its hanzi half
    # still dropped common symbols like →, × and ≤.
    for _hi in range(0xA1, 0xF8):
        for _lo in range(0xA1, 0xFF):
            try:
                add(bytes([_hi, _lo]).decode("gb2312"))
            except UnicodeDecodeError:
                pass  # unassigned GB2312 code point

    chars.discard("\n")
    chars.discard("\r")
    chars.discard("\t")
    return chars


def main():
    chars = collect()
    ordered = sorted(chars)
    text = "".join(ordered)
    os.makedirs(OUT_DIR, exist_ok=True)
    out_path = os.path.join(OUT_DIR, "chars.txt")
    with io.open(out_path, "w", encoding="utf-8", newline="") as f:
        f.write(text)

    digest = hashlib.sha256(text.encode("utf-8")).hexdigest()
    cjk = sum(1 for c in ordered if "\u3400" <= c <= "\u9fff")
    print("unique chars:", len(ordered))
    print("CJK chars:", cjk)
    print("sha256(chars.txt):", digest)
    print("written:", out_path)
    return 0


if __name__ == "__main__":
    sys.exit(main())
