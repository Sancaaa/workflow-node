import { defineConfig } from 'vite';
import { svelte } from '@sveltejs/vite-plugin-svelte';

export default defineConfig({
  plugins: [svelte()],
  base: '/',
  server: {
    port: 5173,
    proxy: {
      '/api': {
        target: 'http://127.0.0.1:8100',
        changeOrigin: true,
      },
      '/metrics': {
        target: 'http://127.0.0.1:8100',
        changeOrigin: true,
      },
      '/sadaharu.jpg': {
        target: 'http://127.0.0.1:8100',
        changeOrigin: true,
      },
      '/workflow-node-mark.svg': {
        target: 'http://127.0.0.1:8100',
        changeOrigin: true,
      },
      '/headnode-mark.svg': {
        target: 'http://127.0.0.1:8100',
        changeOrigin: true,
      },
      '/infra-node-sole.svg': {
        target: 'http://127.0.0.1:8100',
        changeOrigin: true,
      },
      '/orchestra-node-sole.svg': {
        target: 'http://127.0.0.1:8100',
        changeOrigin: true,
      },
    },
  },
  build: {
    outDir: '../static/dist',
    emptyOutDir: true,
    assetsInlineLimit: 0,
  },
});
