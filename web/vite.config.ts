import { defineConfig } from 'vite';
import react from '@vitejs/plugin-react';
import path from 'path';

export default defineConfig({
  plugins: [react()],
  resolve: {
    alias: {
      '@': path.resolve(__dirname, './src'),
    },
  },
  build: {
    outDir: '../internal/webui/dist',
    emptyOutDir: true,
  },
  server: {
    proxy: {
      '/api': 'http://127.0.0.1:8091',
      '/me': 'http://127.0.0.1:8091',
      '/admin': 'http://127.0.0.1:8091',
      '/v1': 'http://127.0.0.1:8091',
      '/v1beta': 'http://127.0.0.1:8091',
    },
  },
});
