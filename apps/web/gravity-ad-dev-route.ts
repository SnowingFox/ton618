import type { IncomingMessage } from "node:http";
import type { Plugin } from "vite";

export const GRAVITY_AD_PATH = "/gravity/ad";

export interface GravityAdDevRouteOptions {
  apiKey: string | undefined;
  /** ton618-server origin that knows the caller's session. */
  serverUrl: string;
  /** Another ad API endpoint, to work on the card without calling Gravity. */
  gravityApi?: string;
  /** The local owner secret, added like the /api proxy does; never sent to the browser. */
  localSecret: () => string | undefined;
}

/**
 * `vite dev` only: the ad route the Next site has as app/gravity/ad/route.ts, with the same
 * handler. Without GRAVITY_API_KEY the plugin does nothing.
 */
export function gravityAdDevRoute({
  apiKey,
  serverUrl,
  gravityApi,
  localSecret,
}: GravityAdDevRouteOptions): Plugin {
  return {
    name: "ton618-gravity-ad-dev-route",
    apply: "serve",
    configureServer(server) {
      if (!apiKey) return;
      server.middlewares.use(GRAVITY_AD_PATH, (req, res, next) => {
        if (req.method !== "POST") return next();
        void (async () => {
          const { handleGravityAdRequest } = (await server.ssrLoadModule(
            "@ton618/core/ads/gravity-ad-handler",
          )) as typeof import("@ton618/core/ads/gravity-ad-handler");
          const response = await handleGravityAdRequest(await toRequest(req, localSecret()), {
            apiKey,
            serverUrl,
            gravityApi,
          });
          res.writeHead(response.status, Object.fromEntries(response.headers));
          res.end(await response.text());
        })().catch(next);
      });
    },
  };
}

async function toRequest(req: IncomingMessage, secret: string | undefined): Promise<Request> {
  const chunks: Buffer[] = [];
  for await (const chunk of req) chunks.push(chunk as Buffer);
  const headers = new Headers();
  for (const [name, value] of Object.entries(req.headers)) {
    if (typeof value === "string") headers.set(name, value);
  }
  if (secret && !headers.has("authorization")) headers.set("authorization", `Bearer ${secret}`);
  return new Request(`http://localhost${GRAVITY_AD_PATH}`, {
    method: "POST",
    headers,
    body: Buffer.concat(chunks).toString("utf8"),
  });
}
