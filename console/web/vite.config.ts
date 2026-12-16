import { gzipSync } from 'node:zlib'
import type { Plugin } from 'vite'
import react from '@vitejs/plugin-react'
import { defineConfig } from 'vitest/config'

// https://vite.dev/config/
export default defineConfig({
  // 产物由 Go BFF 以静态文件托管，挂载路径未定，使用相对路径保证可用。
  base: './',
  plugins: [react(), bundleBudget()],
  server: {
    proxy: {
      '/bff': {
        target: 'http://127.0.0.1:18090',
        changeOrigin: false,
      },
    },
  },
  test: {
    include: ['src/**/*.test.{ts,tsx}'],
    environment: 'jsdom',
    setupFiles: './src/test/setup.ts',
    css: false,
  },
})

// Count lazy chunks as well, so splitting a chunk cannot hide total growth.
function bundleBudget(): Plugin {
  return {
    name: 'authova-bundle-budget',
    apply: 'build',
    generateBundle(_, bundle) {
      let total = 0
      for (const item of Object.values(bundle)) {
        if (item.type === 'asset' && !item.fileName.endsWith('.css')) continue
        const bytes = gzipSync(item.type === 'chunk' ? item.code : item.source).length
        const max = item.type === 'chunk' ? 135000 : 15000
        if (bytes > max) this.error(item.fileName + ' gzip ' + bytes + ' > ' + max)
        total += bytes
      }
      if (total > 210000) this.error('JS and CSS gzip ' + total + ' > 210000')
    },
  }
}
