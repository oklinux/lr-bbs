import { defineConfig } from 'vite'
import vue from '@vitejs/plugin-vue'

export default defineConfig({
  plugins: [vue()],
  server: {
    port: 5187,
    proxy: { '/api': 'http://localhost:8087', '/uploads': 'http://localhost:8087' }
  },
  build: { outDir: 'dist', emptyOutDir: true }
})
