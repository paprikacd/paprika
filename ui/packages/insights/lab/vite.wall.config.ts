import { fileURLToPath } from 'node:url';
import { defineConfig, mergeConfig } from 'vite';
import lab from './vite.config';

// The front page's chart wall (src/wall/wall.tsx): one ES module, its on-demand chunks and one stylesheet, published
// as line/charts/ on the public site. hack/build-landing-with-charts.sh builds it after the gallery.
export default mergeConfig(lab, defineConfig({
  publicDir: false,
  define: { 'process.env.NODE_ENV': JSON.stringify('production') },
  build: {
    outDir: 'dist-wall',
    emptyOutDir: true,
    cssCodeSplit: false,
    modulePreload: { polyfill: false },
    rollupOptions: {
      input: fileURLToPath(new URL('./src/wall/wall.tsx', import.meta.url)),
      preserveEntrySignatures: 'strict',
      output: { entryFileNames: 'wall.js', chunkFileNames: '[name]-[hash].js', assetFileNames: '[name][extname]' },
    },
  },
}));
