import { defineConfig } from 'vite'
import react from '@vitejs/plugin-react'
import tailwind from '@tailwindcss/vite'

export default defineConfig({
  base: '/portal-assets/',
  plugins: [react(), tailwind()],
  build: {
    outDir: '../internal/mcpserver/portal/web',
    emptyOutDir: false,
    rollupOptions: {output: {entryFileNames: 'app.js', assetFileNames: 'app.[ext]', chunkFileNames: '[name]-[hash].js'}},
  },
})
