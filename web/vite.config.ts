import { fileURLToPath, URL } from 'node:url'
import vue from '@vitejs/plugin-vue'
import Components from 'unplugin-vue-components/vite'
import { ElementPlusResolver } from 'unplugin-vue-components/resolvers'
import { defineConfig } from 'vite'
export default defineConfig({
  plugins: [vue(), Components({ resolvers: [ElementPlusResolver({ importStyle: false })], dirs: [], dts: false })],
  resolve: { alias: { '@': fileURLToPath(new URL('./src', import.meta.url)) } },
  server: { host: '0.0.0.0', port: 12822, strictPort: true, proxy: { '/api': { target: process.env.SWR_API_ORIGIN || 'http://127.0.0.1:12821', changeOrigin: true } } },
  build: { sourcemap: false, chunkSizeWarningLimit: 850 },
})
