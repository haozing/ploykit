#!/usr/bin/env python3
"""Unit tests for tools/check_docs_language.py (stdlib unittest only).

Run: python tools/test_check_docs_language.py
"""
import sys
import tempfile
import unittest
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))
import check_docs_language as guard


class ExtractCommentLinesTests(unittest.TestCase):
    def test_line_comment_detected(self):
        src = 'package p\n// 中文注释\nvar x = 1\n'
        self.assertEqual(guard.extract_comment_lines(src), {2: '// 中文注释'})

    def test_strings_and_raw_strings_are_ignored(self):
        src = (
            'package p\n'
            'var a = "// 中文 in string"\n'
            'var b = `// 中文 in raw string\nline two`\n'
            'var c = \'"\'\n'
            'var d = "escaped \\" // 中文"\n'
            '// real 注释\n'
        )
        lines = guard.extract_comment_lines(src)
        self.assertEqual(lines, {7: '// real 注释'})

    def test_block_comment_spans_lines(self):
        src = '/* first 中\nsecond 文 */\nvar x = 1 // tail 字\n'
        lines = guard.extract_comment_lines(src)
        self.assertEqual(lines[1], '/* first 中')
        self.assertEqual(lines[2], 'second 文 */')
        self.assertEqual(lines[3], '// tail 字')

    def test_comment_after_code_on_same_line(self):
        src = 'var x = 1 // explain 说明\n'
        self.assertEqual(guard.extract_comment_lines(src), {1: '// explain 说明'})

    def test_unterminated_block_comment_recovered(self):
        src = '/* 中文\nstill'
        self.assertIn(1, guard.extract_comment_lines(src))


class GuardFixtureTests(unittest.TestCase):
    def make_root(self, files):
        tmp = tempfile.TemporaryDirectory()
        root = Path(tmp.name)
        for rel, content in files.items():
            p = root / rel
            p.parent.mkdir(parents=True, exist_ok=True)
            p.write_text(content, encoding='utf-8')
        self.addCleanup(tmp.cleanup)
        return root

    def test_markdown_scope_and_process_artifacts(self):
        root = self.make_root({
            'README.md': 'English only\n',
            'authorization/README.md': '# 中文 README\n',
            'packages/ui/README.md': '# 中文 UI README\n',
            'docs/plan-old.md': '# 中文 plan\n',
            'docs/delivery-audit-x.md': '# 审计 中文\n',
            'docs/superpowers/plans/plan.md': '# 中文 内部计划\n',
        })
        fails = guard.check_markdown(root)
        joined = '\n'.join(fails)
        self.assertIn('authorization/README.md', joined)
        self.assertIn('docs/plan-old.md', joined)
        self.assertIn('packages/ui/README.md', joined)
        self.assertNotIn('delivery-audit-x.md', joined)
        self.assertNotIn('superpowers/plans', joined)

    def test_go_comment_check_and_baseline_new_stale(self):
        root = self.make_root({
            'billing/x.go': 'package billing\n// 既有中文\nvar s = "中文字符串不报"\n',
            'billing/y.go': 'package billing\nvar raw = `// 中文 raw`\n',
        })
        baseline_path = root / guard.BASELINE_REL
        total = guard.write_baseline(root, baseline_path)
        self.assertEqual(total, 1)
        baseline = guard.load_baseline(baseline_path)
        failures, stale, count, pinned = guard.check_go(root, baseline)
        self.assertEqual(failures, [])
        self.assertEqual(stale, [])
        self.assertEqual(count, 2)
        self.assertEqual(pinned, 1)

        # New Chinese comment line is rejected.
        (root / 'billing/x.go').write_text(
            'package billing\n// 既有中文\n// 新加中文\nvar s = "中文字符串不报"\n',
            encoding='utf-8',
        )
        failures, stale, _, _ = guard.check_go(root, baseline)
        self.assertTrue(any('billing/x.go:3' in f for f in failures), failures)
        self.assertEqual(stale, [])

        # Translating the pinned comment reports a stale baseline entry.
        (root / 'billing/x.go').write_text(
            'package billing\n// translated\n', encoding='utf-8'
        )
        failures, stale, _, _ = guard.check_go(root, baseline)
        self.assertEqual(failures, [])
        self.assertTrue(any('stale baseline entry' in f for f in stale), stale)

    def test_missing_baseline_means_empty_baseline(self):
        root = self.make_root({'billing/x.go': 'package billing\n// 中文\n'})
        failures, stale, _, _ = guard.check_go(root, {})
        self.assertEqual(len(failures), 1)
        self.assertEqual(stale, [])


if __name__ == '__main__':
    unittest.main()
