import { defineConfig } from 'vite'
import react from '@vitejs/plugin-react'
import tailwindcss from '@tailwindcss/vite'
import { ploykitVite } from '@ploykit/vite'

const backend = process.env.BACKEND || 'http://localhost:8030'

export default defineConfig(({ command }) => ({
  plugins: [react(), tailwindcss(), ploykitVite()],
  build: {
    manifest: true,
  },
  resolve: {
    conditions: command === 'serve' ? ['development'] : [],
    dedupe: [
      'react', 'react-dom', 'react-router', 'react-router-dom',
      '@tanstack/react-query', 'zod',
    ],
  },
  server: {
    port: 5173,
    proxy: {
      '/auth': { target: backend, changeOrigin: true },
      '/api': { target: backend, changeOrigin: true },
      '/config': { target: backend, changeOrigin: true },
      '/healthz': { target: backend, changeOrigin: true },
      '/readyz': { target: backend, changeOrigin: true },
      '/uploads': { target: backend, changeOrigin: true },
      '/robots.txt': { target: backend, changeOrigin: true },
      '/sitemap.xml': { target: backend, changeOrigin: true },
    },
  },
}))
