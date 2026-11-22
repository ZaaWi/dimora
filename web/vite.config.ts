import { defineConfig } from 'vite';
import react from '@vitejs/plugin-react';
import legacy from '@vitejs/plugin-legacy';

// The legacy bundle (SystemJS + core-js polyfills) lets old iPads such as the
// iPad Mini 1 (Safari 9) run the app; modern browsers load the ES module build.
export default defineConfig({
  plugins: [
    react(),
    legacy({
      targets: ['ios >= 9', 'safari >= 9', 'defaults'],
      additionalLegacyPolyfills: ['regenerator-runtime/runtime'],
    }),
  ],
  build: {
    outDir: 'dist',
    emptyOutDir: true,
    // Let esbuild lower modern CSS for old Safari instead of assuming evergreen.
    cssTarget: 'safari9',
  },
  server: {
    proxy: {
      '/api': 'http://localhost:8080',
    },
  },
});
