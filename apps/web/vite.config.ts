import path from "node:path";
import tailwindcss from "@tailwindcss/vite";
import react from "@vitejs/plugin-react";
import { defineConfig } from "vite";

const apiTarget = process.env.TON618_API_TARGET ?? "http://127.0.0.1:8618";

export default defineConfig({
  plugins: [react(), tailwindcss()],
  resolve: {
    alias: {
      "@": path.resolve(__dirname, "./src"),
    },
  },
  server: {
    host: "127.0.0.1",
    port: 5178,
    strictPort: false,
    proxy: {
      "/api": {
        target: apiTarget,
        changeOrigin: true,
      },
      "/ws": {
        target: apiTarget,
        ws: true,
        changeOrigin: true,
        // The Go server restarting (or the browser dropping a socket mid-handshake)
        // surfaces as ECONNRESET/EPIPE on the proxied upgrade. That is expected —
        // the client reconnects with backoff — so keep it out of the dev log.
        configure: (proxy) => {
          proxy.on("error", (err) => {
            const code = (err as Error & { code?: string }).code;
            if (code === "ECONNRESET" || code === "EPIPE" || code === "ECONNREFUSED") {
              return;
            }
            console.warn(`[vite] ws proxy error: ${err.message}`);
          });
        },
      },
    },
  },
  build: {
    outDir: "dist",
    sourcemap: true,
  },
});
