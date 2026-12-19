import { defineConfig } from 'tsup';

export default defineConfig({
  entry: {
    cli: './src/bin.ts',
  },
  outDir: 'dist',
  target: 'node20',
  platform: 'node',
  format: 'esm',
  banner: {
    js: '#!/usr/bin/env node\n',
  },
  noExternal: ['@galaxia/core'],
  clean: true,
  dts: false,
  minify: true,
  sourcemap: false,
  splitting: false,
});
