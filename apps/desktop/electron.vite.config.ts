import { resolve } from "node:path";
import { defineConfig } from "electron-vite";
import react from "@vitejs/plugin-react";
import tailwindcss from "@tailwindcss/vite";

export default defineConfig({
  main: {
    // Runtime deps (electron-updater, fix-path, ...) stay in node_modules inside app.asar.
    build: { externalizeDeps: true },
  },
  preload: {
    // The app window runs with `sandbox: true`: its preload can only `require("electron")`, so
    // everything else is bundled into one self-contained CJS file.
    build: { externalizeDeps: false },
  },
  renderer: {
    server: {
      port: Number(process.env.DESKTOP_RENDERER_PORT) || 5179,
      strictPort: true,
    },
    plugins: [react(), tailwindcss()],
    resolve: {
      alias: {
        "@": resolve("src/renderer/src"),
      },
      dedupe: ["react", "react-dom", "@tanstack/react-query"],
    },
  },
});
