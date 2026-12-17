import { defineConfig } from 'vite'
import vue from '@vitejs/plugin-vue'

// Build output is embedded into the Go binary via go:embed.
// During dev, Vite proxies /api to the Go server on 127.0.0.1:8688.
export default defineConfig({
  plugins: [vue()],
  // fnOS gateway serves at /app/qrenamer/ — use absolute path so assets resolve correctly.
  base: '/app/qrenamer/',
  server: {
    port: 5173,
    proxy: {
      '/api': 'http://127.0.0.1:8688'
    }
  },
  build: {
    outDir: '../server/web/dist',
    emptyOutDir: true
  }
})
