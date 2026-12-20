import { readFileSync } from "node:fs";
import { resolve } from "node:path";
import { defineConfig } from "electron-vite";
import react from "@vitejs/plugin-react";
import tailwindcss from "@tailwindcss/vite";

// TON-190: the build profile (server, names, update feed) baked into this build. DESKTOP_PROFILE
// is a path to a profile JSON (scripts/package.ts sets it); default: the public profile.
const profilePath = resolve(process.env.DESKTOP_PROFILE?.trim() || "profiles/public.json");
const profile = JSON.parse(readFileSync(profilePath, "utf8")) as Record<string, unknown>;
const define = { __DESKTOP_PROFILE__: JSON.stringify(profile) };

export default defineConfig({
  main: {
    // Runtime deps (electron-updater, fix-path, ...) stay in node_modules inside app.asar.
    build: { externalizeDeps: true },
    define,
  },
  preload: {
    // The app window runs with `sandbox: true`: its preload can only `require("electron")`, so
    // everything else is bundled into one self-contained CJS file.
    build: { externalizeDeps: false },
    define,
  },
  renderer: {
    define,
    optimizeDeps: {
      // Match build.target so Vite's dev dep optimizer accepts top-level await in
      // dependencies like @novnc/novnc 1.7+ (Vite's default es2020 target rejects it).
      esbuildOptions: {
        target: "es2022",
      },
    },
    build: {
      target: "es2022",
    },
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
