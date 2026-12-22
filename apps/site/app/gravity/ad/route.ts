import { handleGravityAdRequest } from "@ton618/core/ads/gravity-ad-handler"

/**
 * The ad under an answer in the app (packages/core/ads). Off unless GRAVITY_API_KEY is set, and
 * Gravity's sample ad unless GRAVITY_ADS_LIVE=1.
 *
 * TON618_INTERNAL_SERVER_URL is where this process reaches ton618-server to check the session.
 * TON618_SERVER_URL is not enough in production: setting it there would make Next proxy /api.
 */
export function POST(request: Request): Promise<Response> {
  return handleGravityAdRequest(request, {
    apiKey: process.env.GRAVITY_API_KEY,
    live: process.env.GRAVITY_ADS_LIVE === "1",
    serverUrl:
      process.env.TON618_INTERNAL_SERVER_URL ||
      process.env.TON618_SERVER_URL ||
      (process.env.NODE_ENV === "development" ? "http://127.0.0.1:8618" : undefined),
  })
}
