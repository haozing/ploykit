import { defineConfig } from 'vitest/config';

/**
 * 编辑器 + 引擎单测（2026-11-08 layerscape 迁入）：
 *   tests/editor/      —— 编辑器 12 个测试文件（node 环境 + 自带 mock-dom helpers）
 *   tests/constraints/ —— vendored 引擎 15 个测试文件（unit/integration/property/
 *                         golden/perf + fixtures），与 layerscape packages/constraints
 *                         的 vitest 配置逐字同款（include/environment）
 * typecheck 不含 tests（tsconfig exclude *.test.ts，与上游约定一致）。
 */
export default defineConfig({
  test: {
    include: ['tests/**/*.test.ts'],
    environment: 'node',
  },
});
