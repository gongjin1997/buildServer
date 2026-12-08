import { fileURLToPath, URL } from 'node:url'
import vue from '@vitejs/plugin-vue'
import Components from 'unplugin-vue-components/vite'
import { ElementPlusResolver } from 'unplugin-vue-components/resolvers'
import { defineConfig } from 'vite'
import viewportUnitFallback from './scripts/viewport-unit-fallback.mjs'

// Browsers the build supports: Chromium-based Edge and Chrome from version 88 (sites run older Edge releases), with
// syntax and CSS lowered to them. Newer built-ins are polyfilled in src/polyfills.ts; tests/browser-compat.test.ts
// keeps newer CSS selectors and APIs out of the source.
const browsers = ['chrome88', 'edge88', 'firefox78', 'safari14']
export default defineConfig({
  plugins: [vue(), Components({ resolvers: [ElementPlusResolver({ importStyle: 'css' })], dirs: [], dts: false })],
  css: { postcss: { plugins: [viewportUnitFallback()] } },
  resolve: { alias: { '@': fileURLToPath(new URL('./src', import.meta.url)) } },
  server: { host: '0.0.0.0', port: 12822, strictPort: true, proxy: { '/api': { target: process.env.SWR_API_ORIGIN || 'http://127.0.0.1:12821', changeOrigin: true } } },
  build: {
    target: ['es2020', ...browsers],
    cssTarget: browsers,
    sourcemap: false,
    chunkSizeWarningLimit: 850,
    rollupOptions: {
      output: {
        manualChunks(id) {
          // Its own chunk, so the entry imports it before the libraries that may call the built-ins it adds.
          if (id.includes('/src/polyfills.')) return 'polyfills'
          if (!id.includes('node_modules')) return
          if (id.includes('/node_modules/vue/') || id.includes('/node_modules/@vue/') || id.includes('/node_modules/vue-router/') || id.includes('/node_modules/pinia/')) return 'vue-core'
          if (id.includes('/node_modules/@element-plus/icons-vue/')) return 'element-icons'
          if (id.includes('/node_modules/yaml/')) return 'yaml'
          if (id.includes('/node_modules/element-plus/') || id.includes('/node_modules/@element-plus/') || id.includes('/node_modules/@popperjs/') || id.includes('/node_modules/async-validator/') || id.includes('/node_modules/dayjs/') || id.includes('/node_modules/lodash-es/')) return 'element-plus'
        },
      },
    },
  },
})
