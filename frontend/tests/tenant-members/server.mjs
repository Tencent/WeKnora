import { createServer } from 'vite'
import vue from '@vitejs/plugin-vue'
import path from 'node:path'
import { realpathSync } from 'node:fs'

const backend = new URL(process.env.INVITE_BACKEND || '')
if (backend.hostname !== '127.0.0.1' || backend.protocol !== 'http:') {
  throw new Error('Only isolated loopback backend allowed')
}

const server = await createServer({
  configFile: false,
  plugins: [vue()],
  optimizeDeps: { entries: ['tests/tenant-members/index.html'] },
  resolve: {
    alias: [
      { find: '@/utils/request', replacement: path.resolve('tests/tenant-members/request.ts') },
      { find: '@/stores/auth', replacement: path.resolve('tests/tenant-members/auth.ts') },
      { find: '@', replacement: path.resolve('src') },
    ],
  },
  server: {
    host: '127.0.0.1',
    port: 18964,
    strictPort: true,
    fs: { allow: [process.cwd(), realpathSync(path.resolve('node_modules'))] },
    proxy: { '/api': backend.origin },
  },
})

await server.listen()
console.log('INVITE_BROWSER_READY')
