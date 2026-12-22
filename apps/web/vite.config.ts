import { readFileSync } from "node:fs";
import { homedir } from "node:os";
import path from "node:path";
import tailwindcss from "@tailwindcss/vite";
import react from "@vitejs/plugin-react";
import { defineConfig, type ProxyOptions } from "vite";
import { GRAVITY_AD_PATH, gravityAdDevRoute } from "./gravity-ad-dev-route";

/**
 * `make dev-mock-web` (TON618_DEV_MOCK=1): the proxy targets the developer mock sign-in server
 * (`make dev-mock`, default 127.0.0.1:8628) and never adds the local owner secret, so the
 * browser has to sign in (mock personas or real providers) like on a deployed server.
 */
const devMock = /^(1|true|yes)$/i.test(process.env.TON618_DEV_MOCK?.trim() ?? "");

const apiTarget = process.env.TON618_API_TARGET ?? (devMock ? "http://127.0.0.1:8628" : "http://127.0.0.1:8618");

/**
 * The local owner secret ton618-server writes to `$TON618_LOCAL_SECRET_FILE` (default
 * `~/.ton618/local-secret`). With machines enabled the server only trusts loopback callers
 * that present it, so the dev proxy (which runs on this computer) adds it to proxied /api and
 * /ws requests; the browser never sees it. Read per request: the server creates the file on
 * its first boot, possibly after Vite started.
 */
function localSecret(): string | undefined {
  const configured = process.env.TON618_LOCAL_SECRET_FILE?.trim();
  const file = configured
    ? configured.replace(/^~(?=$|\/)/, homedir())
    : path.join(homedir(), ".ton618", "local-secret");
  try {
    const secret = readFileSync(file, "utf8").trim();
    return secret.startsWith("ton_ls_") ? secret : undefined;
  } catch {
    return undefined;
  }
}

/** Only targets on this computer get the secret. */
function isLocalTarget(target: string): boolean {
  try {
    const host = new URL(target).hostname.replace(/^\[|\]$/g, "").toLowerCase();
    return host === "localhost" || host === "::1" || /^127\.\d+\.\d+\.\d+$/.test(host);
  } catch {
    return false;
  }
}

const injectSecret = !devMock && isLocalTarget(apiTarget);

/**
 * Adds `Authorization: Bearer ton_ls_…` unless the request already carries a token.
 * Also normalizes same-origin LAN dev requests (e.g. phone browsing `http://192.168.1.x:5178`)
 * to `apiTarget` Origin so `ton618-server`'s strict WebSocket/CSRF origin check allows them
 * while still rejecting cross-site origins whose host differs from Vite's own Host header.
 */
const withLocalSecret: ProxyOptions["configure"] = (proxy) => {
  if (!injectSecret) return;
  const targetOrigin = (() => {
    try {
      const u = new URL(apiTarget);
      return `${u.protocol}//${u.host}`;
    } catch {
      return apiTarget;
    }
  })();
  const rewrite = (
    proxyReq: { getHeader(name: string): unknown; setHeader(name: string, value: string): void },
    req: { headers?: Record<string, string | string[] | undefined> },
  ) => {
    const incomingHost = typeof req.headers?.host === "string" ? req.headers.host.trim().toLowerCase() : "";
    const incomingOrigin = typeof req.headers?.origin === "string" ? req.headers.origin.trim() : "";
    if (incomingHost && incomingOrigin) {
      try {
        const parsedOrigin = new URL(incomingOrigin);
        if (parsedOrigin.host.toLowerCase() === incomingHost) {
          proxyReq.setHeader("Origin", targetOrigin);
        }
      } catch {
        // leave malformed origin untouched so server rejects it
      }
    }
    if (!proxyReq.getHeader("authorization")) {
      const secret = localSecret();
      if (secret) proxyReq.setHeader("Authorization", `Bearer ${secret}`);
    }
  };
  proxy.on("proxyReq", rewrite);
  proxy.on("proxyReqWs", rewrite);
};

/** Ads under answers in `vite dev`, only with a Gravity key in this process's environment. */
const gravityApiKey = process.env.GRAVITY_API_KEY?.trim() || undefined;

export default defineConfig(({ command }) => ({
  plugins: [
    react(),
    tailwindcss(),
    gravityAdDevRoute({
      apiKey: gravityApiKey,
      serverUrl: apiTarget,
      gravityApi: process.env.GRAVITY_API_URL,
      localSecret: () => (injectSecret ? localSecret() : undefined),
    }),
  ],
  define:
    command === "serve" && gravityApiKey
      ? { "import.meta.env.VITE_AD_ENDPOINT": JSON.stringify(GRAVITY_AD_PATH) }
      : {},
  resolve: {
    alias: {
      "@": path.resolve(__dirname, "./src"),
    },
  },
  server: {
    // Loopback only: the proxy adds the local owner secret, so it must not be reachable from
    // the LAN or from containers (they reach host ports through host.docker.internal, which
    // the server sees as a non-local Host; keep this on 127.0.0.1).
    host: "127.0.0.1",
    port: 5178,
    strictPort: false,
    proxy: {
      "/api": {
        target: apiTarget,
        changeOrigin: true,
        configure: withLocalSecret,
      },
      // Model gateway (Settings → API keys curl snippet). No local secret: it needs a real key.
      "/gateway": {
        target: apiTarget,
        changeOrigin: true,
      },
      // Sandboxed previews (TON-253). No local secret injected: strict opaque-origin isolation.
      "/sandbox-preview": {
        target: apiTarget,
        changeOrigin: true,
        ws: true,
      },
      "/ws": {
        target: apiTarget,
        ws: true,
        changeOrigin: true,
        // The Go server restarting (or the browser dropping a socket mid-handshake)
        // surfaces as ECONNRESET/EPIPE on the proxied upgrade. That is expected —
        // the client reconnects with backoff — so keep it out of the dev log.
        configure: (proxy, options) => {
          withLocalSecret?.(proxy, options);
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
  optimizeDeps: {
    // Match build.target so Vite's dev dep optimizer accepts top-level await in
    // dependencies like @novnc/novnc 1.7+ (Vite's default es2020 target rejects it).
    esbuildOptions: {
      target: "es2022",
    },
  },
  build: {
    target: "es2022",
    outDir: "dist",
    sourcemap: true,
  },
}));
