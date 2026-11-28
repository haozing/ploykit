import { defineConfig } from 'vitest/config';

export default defineConfig({
  test: {
    include: ['tests/**/*.test.ts'],
    environment: 'node',
    reporters: ['default'],
    // Rendering two contact sheets through resvg can exceed the default 5s.
    testTimeout: 30_000,
  },
});
