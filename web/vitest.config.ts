import { svelte } from '@sveltejs/vite-plugin-svelte';
import { configDefaults, defineConfig } from 'vitest/config';

// Separate from vite.config.ts: tests need neither Tailwind nor the dev proxy.
export default defineConfig({
  // The plugin compiles the runes of `.svelte.ts` modules.
  plugins: [svelte({ configFile: false })],
  // Svelte's client runtime rather than its server one.
  resolve: { conditions: ['browser'] },
  test: {
    environment: 'jsdom',
    include: ['src/**/*.test.ts'],
    exclude: [...configDefaults.exclude, 'dist/**'],
  },
});
