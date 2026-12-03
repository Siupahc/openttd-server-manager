import { mkdirSync, writeFileSync } from 'node:fs';
import type { ClientRequest, IncomingMessage } from 'node:http';
import { resolve } from 'node:path';
import { svelte } from '@sveltejs/vite-plugin-svelte';
import tailwindcss from '@tailwindcss/vite';
import { defineConfig, type Plugin } from 'vite';

const API_TARGET = 'http://localhost:8080';

/**
 * Vite empties `dist/` before each build, which removes the committed
 * `.gitkeep`. Write it back so `//go:embed all:dist` always has a file and
 * `git status` stays clean.
 */
function preserveGitkeep(): Plugin {
  let outDir = '';
  return {
    name: 'preserve-gitkeep',
    apply: 'build',
    configResolved(config) {
      outDir = resolve(config.root, config.build.outDir);
    },
    closeBundle() {
      mkdirSync(outDir, { recursive: true });
      writeFileSync(resolve(outDir, '.gitkeep'), '');
    },
  };
}

/**
 * `changeOrigin` rewrites `Host` but leaves `Origin` pointing at the Vite dev
 * server, which a same-origin check in the backend (notably on the WebSocket
 * upgrade) would reject. Align `Origin` only for requests that really come from
 * the dev server's own pages, so cross-site requests are still rejected.
 */
function alignOrigin(proxyReq: ClientRequest, req: IncomingMessage): void {
  const { origin, host } = req.headers;
  if (origin && host && URL.canParse(origin) && new URL(origin).host === host) {
    proxyReq.setHeader('origin', API_TARGET);
  }
}

export default defineConfig({
  plugins: [svelte(), tailwindcss(), preserveGitkeep()],
  server: {
    port: 5173,
    strictPort: true,
    proxy: {
      '/api': {
        target: API_TARGET,
        changeOrigin: true,
        ws: true,
        configure: (proxy) => {
          proxy.on('proxyReq', alignOrigin);
          proxy.on('proxyReqWs', alignOrigin);
        },
      },
    },
  },
  build: {
    outDir: 'dist',
    emptyOutDir: true,
  },
});
