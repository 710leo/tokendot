import { defineConfig } from 'vitest/config';
import { mockApi } from './mock/plugin';

// Three ways to run the frontend:
// - `pnpm dev`: the mock API, unless TOKENDOT_API points at a real Go server.
// - `pnpm build`: production bundle for the Go server to embed; no mock.
// - `--mode e2e`: same bundle in dist-e2e, and `vite preview` serves the mock.
export default defineConfig(({ command, mode }) => {
  const upstream = process.env.TOKENDOT_API;
  const e2e = mode === 'e2e';
  const useMock = e2e || (command === 'serve' && !upstream);
  return {
    // The Go server may mount the UI anywhere; relative asset paths keep it portable.
    base: './',
    esbuild: { jsx: 'automatic' },
    plugins: useMock ? [mockApi()] : [],
    build: {
      outDir: e2e ? 'dist-e2e' : 'dist',
      emptyOutDir: true,
      target: 'es2022',
    },
    server: upstream ? { proxy: { '/api': { target: upstream, changeOrigin: false } } } : {},
    test: { include: ['src/**/*.test.ts', 'mock/**/*.test.ts'], environment: 'node' },
  };
});
