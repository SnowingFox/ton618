import { readFileSync } from 'node:fs';
import { defineConfig } from 'tsup';

const { version } = JSON.parse(readFileSync(new URL('./package.json', import.meta.url), 'utf-8')) as { version: string };

export default defineConfig({
  entry: {
    cli: './src/bin.ts',
  },
  outDir: 'dist',
  target: 'node20',
  platform: 'node',
  format: 'esm',
  banner: {
    // Bundled CommonJS dependencies (picocolors) call require(); ESM has none, so give them one.
    js: "#!/usr/bin/env node\nimport { createRequire as __tonCreateRequire } from 'node:module';\nconst require = __tonCreateRequire(import.meta.url);\n",
  },
  // One self-contained file: the server syncs dist/cli.js alone into cloud sandboxes and
  // machines (no node_modules there), so every dependency is bundled; only node: built-ins stay
  // external.
  noExternal: [/.*/],
  // `ton --version` without a package.json beside the bundle (synced into sandboxes alone).
  define: { __TON_CLI_VERSION__: JSON.stringify(version) },
  clean: true,
  dts: false,
  minify: true,
  sourcemap: false,
  splitting: false,
});
