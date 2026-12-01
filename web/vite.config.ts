import { defineConfig } from 'vite'
import vue from '@vitejs/plugin-vue'
import { resolve } from 'path'

export default defineConfig({
  plugins: [vue()],
  // The Go server embeds web/dist and serves it under /app (env.ConsolePath).
  // Router paths stay relative to this base.
  base: '/app/',
  resolve: {
    alias: {
      '@': resolve(__dirname, 'src'),
    },
  },
  server: {
    port: 5173,
    proxy: {
      // The console's own api sits UNDER the SPA base, so it has to be proxied explicitly or vite's
      // history fallback answers it with index.html.
      '/app/api': {
        target: 'http://localhost:3000',
        changeOrigin: true,
      },
      '/api': {
        target: 'http://localhost:3000',
        changeOrigin: true,
      },
    },
  },
})
