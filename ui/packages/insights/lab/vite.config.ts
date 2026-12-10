import { defineConfig } from 'vite';
import react from '@vitejs/plugin-react';
import tailwindcss from '@tailwindcss/vite';
import { fileURLToPath, URL } from 'node:url';

// Loopback by default. WIDGET_LAB_HOST=0.0.0.0 exposes the dev server on the
// network on purpose; Vite's host-header check stays enabled in both cases.
// Relative base: the static build is published under an unknown URL prefix, so
// every emitted script, stylesheet, font and public/ URL resolves from the page.

// The renderer is production's: `@insights/*` points at the package's src/,
// and nothing is held in a copy. One module graph serves production and the lab,
// so one widget registry holds every registration (src/renderer-extensions/README.md).
// Production files resolve packages from this lab's node_modules through `dedupe`,
// so one React and one TanStack Charts serve both.
const repoRoot = fileURLToPath(new URL('../../../..', import.meta.url));
const insightsDir = fileURLToPath(new URL('../src', import.meta.url));

export default defineConfig({
  base: './',
  // Tailwind builds only the utilities production's Insights modules use (src/insights-utilities.css).
  plugins: [react(), tailwindcss()],
  resolve: {
    alias: [{ find: /^@insights\//, replacement: `${insightsDir}/` }],
    // react-grid-layout and react-resizable (its CSS) are imported by production's canvas.tsx, which sits in the
    // package's src/ where this lab's node_modules is not on the resolution path. They resolve from the lab root only through here.
    dedupe: ['react', 'react-dom', '@tanstack/charts', 'd3-hierarchy', 'd3-scale', 'd3-shape', 'lucide-react', 'react-grid-layout', 'react-resizable', 'yaml', 'zod'],
  },
  server: {
    host: process.env.WIDGET_LAB_HOST || '127.0.0.1',
    port: Number(process.env.WIDGET_LAB_PORT || process.env.PORT || 3000),
    // A stale server on the port fails the start instead of the lab moving to another port.
    strictPort: true,
    allowedHosts: process.env.WIDGET_LAB_ALLOWED_HOSTS === 'true' ? true : undefined,
    hmr: process.env.DISABLE_HMR === 'true' ? false : undefined,
    // Production sources live outside the lab root; the repository is the allowed root.
    fs: { allow: [repoRoot] },
  },
  build: {
    outDir: 'dist',
    sourcemap: false,
    rollupOptions: {
      output: {
        manualChunks: { 'chart-runtime': ['@tanstack/charts'] },
      },
      onwarn(warning, warn) {
        // Production modules keep their "use client" directives; Rollup ignores them here.
        if (warning.code === 'MODULE_LEVEL_DIRECTIVE') return;
        warn(warning);
      },
    },
  },
});
