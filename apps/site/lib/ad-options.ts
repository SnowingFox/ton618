import { gravityKeyFromEnv, type GravityAdHandlerOptions } from "@ton618/core/ads/gravity-ad-handler"

/**
 * Read on every request, so a new key or switching off needs only /etc/ton618/site.env and a restart.
 * TON618_INTERNAL_SERVER_URL is where this process reaches ton618-server; TON618_SERVER_URL would
 * make Next proxy /api as well.
 */
export function adOptions(): GravityAdHandlerOptions {
  return {
    apiKey: gravityKeyFromEnv(process.env),
    serverUrl: process.env.TON618_INTERNAL_SERVER_URL || process.env.TON618_SERVER_URL,
    gravityApi: process.env.GRAVITY_API_URL,
  }
}
