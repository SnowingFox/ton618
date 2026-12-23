/**
 * The page never sees Gravity's impression address. It gets a sealed token instead and hands it back
 * once, to our own server, when the card has been on screen. Sealed with a key made from the API
 * key, so nobody can make this server call an address of their choice.
 */
const TOKEN_LIFETIME_MS = 60 * 60 * 1000;

async function sealingKey(secret: string): Promise<CryptoKey> {
  const digest = await crypto.subtle.digest("SHA-256", new TextEncoder().encode(`ton618 ad view:${secret}`));
  return crypto.subtle.importKey("raw", digest, "AES-GCM", false, ["encrypt", "decrypt"]);
}

export async function sealImpression(url: string, secret: string, now = Date.now()): Promise<string> {
  const iv = crypto.getRandomValues(new Uint8Array(12));
  const text = new TextEncoder().encode(JSON.stringify({ url, until: now + TOKEN_LIFETIME_MS }));
  const sealed = new Uint8Array(await crypto.subtle.encrypt({ name: "AES-GCM", iv }, await sealingKey(secret), text));
  return Buffer.concat([iv, sealed]).toString("base64url");
}

/** The address in `token`, or null when it is not ours, was changed, or is too old. */
export async function openImpression(token: string, secret: string, now = Date.now()): Promise<string | null> {
  try {
    const bytes = new Uint8Array(Buffer.from(token, "base64url"));
    const text = await crypto.subtle.decrypt({ name: "AES-GCM", iv: bytes.subarray(0, 12) }, await sealingKey(secret), bytes.subarray(12));
    const { url, until } = JSON.parse(new TextDecoder().decode(text)) as { url?: unknown; until?: unknown };
    return typeof url === "string" && typeof until === "number" && until > now ? url : null;
  } catch {
    return null;
  }
}
