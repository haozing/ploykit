#!/usr/bin/env python3
"""Language guard: public-facing surfaces stay English.

Policy pinned by this guard:
  * Markdown: root README.md, root AGENTS.md, docs/*.md, docs/adr/*.md and the
    public package READMEs listed below are English-only. Chinese is tolerated
    in example/** and *_test.go (product/author domains) and in process
    artifacts: docs/delivery-audit-*.md and docs/superpowers/plans/** (working
    records that may quote Chinese field reports verbatim) — those paths are
    excluded explicitly below, never by accident of a non-recursive glob.
  * Go comments: every non-test .go file in the root module (nested modules,
    example/**, templates/**, packages/**, node_modules and generated embedded
    snapshots excluded) must keep its comments English. Only comments are
    scanned — Chinese string literals are governed by a separate string policy
    and must not force whole-file exemptions. Comments are extracted with a
    small Go lexical scanner (// line comments, /* */ block comments) so
    strings and raw strings can never produce false positives.
  * Known pre-existing Chinese comments are pinned line-by-line (hash of the
    comment text) in tools/docs_language_baseline.txt. A new Chinese comment
    line fails. A baseline entry that no longer matches a Chinese comment line
    is reported as stale (non-fatal by default so concurrent translations do
    not break unrelated work; pass --strict-baseline to make stale entries
    fatal). Regenerate/prune with --write-baseline after translating/importing.

Run: python tools/check_docs_language.py
"""
from __future__ import annotations

import hashlib
import re
import sys
from collections import Counter
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
BASELINE_REL = 'tools/docs_language_baseline.txt'

# CJK unified ideographs + Extension A + compatibility ideographs + 〇.
CJK = re.compile(r'[\u3007\u3400-\u4dbf\u4e00-\u9fff\uf900-\ufaff]')

# Process artifacts: delivery audits and execution plans are working records
# that may quote Chinese field reports verbatim; everything else under docs/
# (including docs/adr/) is framework contract surface and stays English-only.
PROCESS_DOC_PREFIXES = ('delivery-audit-',)
PROCESS_DOC_DIRS = {'superpowers'}

# Public package READMEs are npm/Go consumer-facing docs. Keep this list in
# sync with the tracked READMEs inside packages/ and the exported Go packages.
PACKAGE_READMES = (
    'authorization/README.md',
    'packages/runtime/README.md',
    'packages/ui/README.md',
    'packages/vite/README.md',
    'billing/adapters/sim/README.md',
)

# Top-level directories that belong to nested modules, generated template
# snapshots, frontend packages or process artifacts rather than the root Go
# module's public comment surface.
GO_SKIP_TOP = {
    '.git', '.audit-parts', '.zcode', 'docs', 'example', 'factory',
    'node_modules', 'packages', 'templates', 'tovideo',
}
GO_SKIP_PARTS = {'node_modules', 'testdata', 'dist', '_embedded'}
GO_SKIP_PREFIXES = ('cmd/ploykit/embedded/',)


def md_targets(root: Path) -> list[Path]:
    docs = root / 'docs'
    targets = [
        root / 'README.md',
        root / 'AGENTS.md',
        *(root / rel for rel in PACKAGE_READMES),
        *[
            f for f in sorted(docs.glob('*.md'))
            if not f.name.startswith(PROCESS_DOC_PREFIXES)
            and not any(part in PROCESS_DOC_DIRS for part in f.relative_to(root).parts[:-1])
        ],
        *sorted((docs / 'adr').glob('*.md')),
    ]
    return [f for f in targets if f.is_file()]


def go_targets(root: Path) -> list[Path]:
    out = []
    for p in sorted(root.rglob('*.go')):
        rel = p.relative_to(root).as_posix()
        parts = rel.split('/')
        if parts[0] in GO_SKIP_TOP:
            continue
        if any(part in GO_SKIP_PARTS for part in parts):
            continue
        if rel.startswith(GO_SKIP_PREFIXES):
            continue
        if p.name.endswith('_test.go'):
            continue
        out.append(p)
    return out


def extract_comment_lines(src: str) -> dict[int, str]:
    """Return line number -> comment text on that line.

    Implements just enough Go lexing to distinguish comments from string and
    rune literals: `//` line comments, `/* */` block comments, double-quoted
    strings (with backslash escapes), backtick raw strings (may span lines) and
    single-quoted rune literals. Comments on the same physical line are joined.
    """
    out: dict[int, str] = {}

    def emit(lineno: int, text: str) -> None:
        text = text.strip()
        if not text:
            return
        if lineno in out:
            out[lineno] = out[lineno] + ' ' + text
        else:
            out[lineno] = text

    i, n, line = 0, len(src), 1
    while i < n:
        ch = src[i]
        if ch == '\n':
            line += 1
            i += 1
            continue
        if ch == '/' and i + 1 < n and src[i + 1] == '/':
            j = src.find('\n', i)
            if j == -1:
                j = n
            emit(line, src[i:j])
            i = j
            continue
        if ch == '/' and i + 1 < n and src[i + 1] == '*':
            j = i + 2
            seg_start = i
            closed = False
            while j < n:
                if src[j] == '*' and j + 1 < n and src[j + 1] == '/':
                    seg = src[seg_start:j + 2]
                    for k, part in enumerate(seg.split('\n')):
                        if k > 0:
                            line += 1
                        emit(line, part)
                    j += 2
                    closed = True
                    break
                j += 1
            if not closed:
                seg = src[seg_start:n]
                for k, part in enumerate(seg.split('\n')):
                    if k > 0:
                        line += 1
                    emit(line, part)
                j = n
            i = j
            continue
        if ch == '"' or ch == "'":
            quote = ch
            i += 1
            while i < n:
                c = src[i]
                if c == '\\':
                    if i + 1 < n and src[i + 1] == '\n':
                        line += 1
                    i += 2
                    continue
                if c == '\n':
                    # Unterminated literal: recover at the newline.
                    line += 1
                    i += 1
                    break
                i += 1
                if c == quote:
                    break
            continue
        if ch == '`':
            i += 1
            while i < n:
                c = src[i]
                if c == '`':
                    i += 1
                    break
                if c == '\n':
                    line += 1
                i += 1
            continue
        i += 1
    return out


def cjk_comment_lines(path: Path) -> dict[int, str]:
    src = path.read_text(encoding='utf-8')
    return {
        lineno: text
        for lineno, text in extract_comment_lines(src).items()
        if CJK.search(text)
    }


def comment_hash(text: str) -> str:
    return hashlib.sha256(text.encode('utf-8')).hexdigest()


def load_baseline(path: Path) -> dict[str, Counter]:
    baseline: dict[str, Counter] = {}
    if not path.is_file():
        return baseline
    for i, raw in enumerate(path.read_text(encoding='utf-8').splitlines(), 1):
        line = raw.strip()
        if not line or line.startswith('#'):
            continue
        parts = raw.split('\t')
        if len(parts) != 2:
            raise SystemExit(f'baseline {path}:{i}: expected "<relpath>\\t<sha256>"')
        rel, digest = parts[0].strip(), parts[1].strip()
        baseline.setdefault(rel, Counter())[digest] += 1
    return baseline


def check_markdown(root: Path) -> list[str]:
    failures = []
    for f in md_targets(root):
        rel = f.relative_to(root).as_posix()
        for i, line in enumerate(f.read_text(encoding='utf-8').splitlines(), 1):
            if CJK.search(line):
                failures.append(f'{rel}:{i}: {line.strip()[:70]}')
    return failures


def check_go(root: Path, baseline: dict[str, Counter]) -> tuple[list[str], list[str], int, int]:
    failures: list[str] = []
    stale: list[str] = []
    files = go_targets(root)
    seen_files = set()
    for p in files:
        rel = p.relative_to(root).as_posix()
        seen_files.add(rel)
        observed: Counter = Counter()
        text_by_line = cjk_comment_lines(p)
        lines_by_hash: dict[str, list[int]] = {}
        for lineno, text in text_by_line.items():
            h = comment_hash(text)
            observed[h] += 1
            lines_by_hash.setdefault(h, []).append(lineno)
        allowed = baseline.get(rel, Counter())
        for h, obs_count in observed.items():
            extra = obs_count - allowed[h]
            if extra > 0:
                for lineno in lines_by_hash[h][:extra]:
                    failures.append(f'{rel}:{lineno}: {text_by_line[lineno][:70]}')
        for h, count in (allowed - observed).items():
            stale.append(
                f'{rel}: stale baseline entry {h[:12]}… ({count} occurrence(s) no longer '
                'matches a Chinese comment line — run --write-baseline to prune)'
            )
    for rel, allowed in sorted(baseline.items()):
        if rel not in seen_files and sum(allowed.values()) > 0:
            stale.append(f'{rel}: stale baseline entry for missing file ({sum(allowed.values())} hash(es))')
    pinned = sum(sum(c.values()) for c in baseline.values())
    return failures, stale, len(files), pinned


def write_baseline(root: Path, path: Path) -> int:
    rows = ['# Generated by: python tools/check_docs_language.py --write-baseline',
            '# Format: <repo-relative path>\\t<sha256 of the exact comment line text>',
            '# This baseline only shrinks; translate comments instead of adding entries.']
    total = 0
    for p in go_targets(root):
        rel = p.relative_to(root).as_posix()
        for text in sorted(cjk_comment_lines(p).values()):
            rows.append(f'{rel}\t{comment_hash(text)}')
            total += 1
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_text('\n'.join(rows) + '\n', encoding='utf-8')
    return total


def main(argv: list[str] | None = None) -> int:
    argv = sys.argv[1:] if argv is None else argv
    root = ROOT
    baseline_path = root / BASELINE_REL
    # Minimal --root / --baseline overrides keep the guard unit-testable.
    args = list(argv)
    if '--root' in args:
        i = args.index('--root')
        root = Path(args[i + 1]).resolve()
        baseline_path = root / BASELINE_REL
        del args[i:i + 2]
    if '--baseline' in args:
        i = args.index('--baseline')
        baseline_path = Path(args[i + 1]).resolve()
        del args[i:i + 2]
    if '--write-baseline' in args:
        args = [a for a in args if a != '--write-baseline']
        if args:
            print(f'usage: {sys.argv[0]} [--write-baseline] [--strict-baseline] [--root DIR] [--baseline FILE]', file=sys.stderr)
            return 2
        total = write_baseline(root, baseline_path)
        print(f'wrote {total} baseline entries to {baseline_path}')
        return 0
    strict_baseline = '--strict-baseline' in args
    args = [a for a in args if a != '--strict-baseline']
    if args:
        print(f'usage: {sys.argv[0]} [--write-baseline] [--strict-baseline] [--root DIR] [--baseline FILE]', file=sys.stderr)
        return 2

    # Missing baseline is an empty baseline (everything is checked).
    baseline = load_baseline(baseline_path)
    md_fail = check_markdown(root)
    go_fail, stale, go_count, pinned = check_go(root, baseline)
    failures = md_fail + go_fail + (stale if strict_baseline else [])
    if stale and not strict_baseline:
        print(f'NOTE: {len(stale)} stale baseline entr{"y" if len(stale) == 1 else "ies"} '
              '(run --write-baseline to prune; non-fatal unless --strict-baseline)')
    if failures:
        print(f'FAIL: {len(failures)} violation(s) on English-only surfaces:')
        for f in failures[:40]:
            print('  ' + f)
        if len(failures) > 40:
            print(f'  ... and {len(failures) - 40} more')
        return 1
    print(
        f'OK: {len(md_targets(root))} docs + {go_count} Go files checked '
        f'({pinned} pre-existing Chinese comment line(s) pinned in {BASELINE_REL}; '
        'no new violations)'
    )
    return 0


if __name__ == '__main__':
    sys.exit(main())
