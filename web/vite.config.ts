import vue from '@vitejs/plugin-vue'
import { defineConfig } from 'vitest/config'

export default defineConfig({
  plugins: [vue()],
  build: {
    // The content security policy allows no data: addresses, so a small file has
    // to stay a file.
    assetsInlineLimit: 0,
    // public/.gitkeep is copied into dist, which web/embed.go needs to compile.
    emptyOutDir: true,
  },
  // For `npm run dev`, with the app running on its usual port. The api refuses a
  // write whose Host isn't the one that the page came from.
  server: { proxy: { '/api': { target: 'http://localhost:8080', changeOrigin: false } } },
  test: {
    environment: 'jsdom',
    include: ['src/**/*.test.ts'],
    setupFiles: ['src/testing/setup.ts'],
    restoreMocks: true,
    // The usual 5 seconds are too short on a busy computer. This hides nothing: the
    // tests wait for a state, not for a time.
    testTimeout: 30_000,
  },
})
