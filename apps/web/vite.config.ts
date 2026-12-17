import { readFileSync } from "node:fs";
import { homedir } from "node:os";
import path from "node:path";
import tailwindcss from "@tailwindcss/vite";
import react from "@vitejs/plugin-react";
import { defineConfig, type ProxyOptions } from "vite";

/**
 * `make dev-mock-web` (GALAXIA_DEV_MOCK=1): the proxy targets the developer mock sign-in server
 * (`make dev-mock`, default 127.0.0.1:8628) and never adds the local owner secret, so the
 * browser has to sign in (mock personas or real providers) like on a deployed server.
 */
// TON-187: the TON618_* names are still read as a fallback (GALAXIA_* wins when both are set).
const devMock = /^(1|true|yes)$/i.test((process.env.GALAXIA_DEV_MOCK ?? process.env.TON618_DEV_MOCK)?.trim() ?? "");

const apiTarget =
  process.env.GALAXIA_API_TARGET ??
  process.env.TON618_API_TARGET ??
  (devMock ? "http://127.0.0.1:8628" : "http://127.0.0.1:8618");

/**
 * The local owner secret galaxia-server writes to `$GALAXIA_LOCAL_SECRET_FILE` (default
 * `~/.galaxia/local-secret`). With machines enabled the server only trusts loopback callers
 * that present it, so the dev proxy (which runs on this computer) adds it to proxied /api and
 * /ws requests; the browser never sees it. Read per request: the server creates the file on
 * its first boot, possibly after Vite started.
 */
function localSecret(): string | undefined {
  const configured =
    process.env.GALAXIA_LOCAL_SECRET_FILE?.trim() || process.env.TON618_LOCAL_SECRET_FILE?.trim();
  const files = configured
    ? [configured.replace(/^~(?=$|\/)/, homedir())]
    : [path.join(homedir(), ".galaxia", "local-secret"), path.join(homedir(), ".ton618", "local-secret")];
  for (const file of files) {
    try {
      const secret = readFileSync(file, "utf8").trim();
      // Secrets minted before TON-187 start with ton_ls_: still accepted.
      if (secret.startsWith("galaxia_ls_") || secret.startsWith("ton_ls_")) return secret;
    } catch {
      // try the next location
    }
  }
  return undefined;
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
 * Adds `Authorization: Bearer galaxia_ls_…` unless the request already carries a token.
 * Also normalizes same-origin LAN dev requests (e.g. phone browsing `http://192.168.1.x:5178`)
 * to `apiTarget` Origin so `galaxia-server`'s strict WebSocket/CSRF origin check allows them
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

export default defineConfig({
  plugins: [react(), tailwindcss()],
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
  build: {
    outDir: "dist",
    sourcemap: true,
  },
});
