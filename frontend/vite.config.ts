/// <reference types="vitest/config" />
import { defineConfig } from 'vite'
import react from '@vitejs/plugin-react'
import tailwindcss from '@tailwindcss/vite'

export default defineConfig({
  plugins: [react(), tailwindcss()],
  server: {
    port: 3000,
    proxy: {
      '/api': 'http://localhost:8080',
      // KRATOS_PUBLIC_URL=/_auth, as nginx serves it in the standalone setup.
      '/_auth': { target: 'http://localhost:4433', rewrite: (path) => path.replace(/^\/_auth/, '') },
    },
  },
  build: {
    outDir: 'dist',
    // The CSP allows fonts from 'self' only; an inlined data: woff2 is blocked.
    assetsInlineLimit: (file) => (file.endsWith('.woff2') ? false : undefined),
  },
  test: {
    // jsdom: the pages read matchMedia, IntersectionObserver, ResizeObserver
    // and navigator.clipboard, none of which a node environment has.
    environment: 'jsdom',
    // Explicit `import { it } from 'vitest'` in every test file instead of the
    // global API: `globals: true` would also require "types": ["vitest/globals"]
    // in tsconfig.json, and tsconfig has to stay untouched so `tsc` in the
    // build gate keeps seeing exactly the production sources it sees today.
    globals: false,
    setupFiles: ['./src/test/setup.ts'],
    // jsdom has no canvas, and axe-core asks for a 2d context while computing
    // colour contrast. The resulting "Not implemented" line is environment
    // noise, not a finding, and it would otherwise sit in the middle of the CI
    // output looking like a failure.
    onConsoleLog(log) {
      if (typeof log === 'string' && log.includes("HTMLCanvasElement's getContext")) return false
    },
    // Test files must never be part of a production bundle graph.
    include: ['src/**/*.{test,spec}.{ts,tsx}'],
    coverage: {
      provider: 'v8',
      reporter: ['text', 'html'],
      reportsDirectory: './coverage',
      include: [
        'src/**/*.{ts,tsx}',
        // Entrypoints and ambient declarations are not logic worth measuring.
        '!src/main.tsx',
        '!src/types.d.ts',
        '!src/test/**',
        '!src/vite-env.d.ts',
        // Types only: transpiles to an empty module, so every line counts as
        // uncovered and would drag the number down for no reason.
        '!src/**/*.d.ts',
        // Insurance: the test files run 100% by definition, so if a future
        // vitest stopped filtering them they would inflate the total.
        '!src/**/*.{test,spec}.{ts,tsx}',
      ],
      thresholds: {
        lines: 40,
        functions: 40,
        branches: 35,
        statements: 40,
      },
    },
  },
})
