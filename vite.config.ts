import { defineConfig } from 'vitest/config';
import react from '@vitejs/plugin-react';

export default defineConfig({
  plugins: [react()],
  // embedded into the Go binary (internal/web)
  build: { outDir: 'internal/web/build/dist', emptyOutDir: true },
  server: { port: 5173, proxy: { '/api': { target: 'http://127.0.0.1:7777', changeOrigin: true } } },
  test: { environment: 'node' },
});
