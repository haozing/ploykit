import { defineConfig } from 'vitest/config'



// File-level `// @vitest-environment node` comments override the default jsdom environment.
// @tanstack/* inline: the router-tanstack hydration regression test needs vi.doMock on
// '@tanstack/router-core/isServer' (simulating the server variant of renderx ESBUILD_ALIASES) --
// externalized native ESM does not go through the vite-node module graph, so the mock does not apply.
export default defineConfig({
  test: {
    environment: 'jsdom',
    server: {
      deps: {
        inline: [/@tanstack[\\/]/],
      },
    },
  },
})
