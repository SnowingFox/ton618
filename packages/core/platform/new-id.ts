/**
 * Client-side ids that work on every origin.
 *
 * `crypto.randomUUID` only exists in secure contexts (HTTPS or localhost). The app is also
 * opened over plain HTTP: a phone on the LAN, or a self-host without TLS. There the method is
 * undefined and calling it throws. `crypto.getRandomValues` is available on insecure origins
 * too, so it backs the same RFC 4122 v4 shape; `Math.random` is the last resort for runtimes
 * without Web Crypto at all.
 *
 * Use `newId()` for every client id (request ids, optimistic rows, queue entries, tabs). A guard
 * test (`secure-context.guard.test.ts`) fails if client code calls randomUUID directly.
 */

/** The parts of Web Crypto `newIdWith` reads. Both are optional so fallbacks can be tested. */
export interface IdCrypto {
  randomUUID?: () => string;
  getRandomValues?: <T extends ArrayBufferView | null>(array: T) => T;
}

/** A random RFC 4122 version 4 UUID, e.g. `3b241101-e2bb-4255-8caf-4136c566a962`. */
export function newId(): string {
  return newIdWith(typeof globalThis.crypto === "undefined" ? undefined : (globalThis.crypto as IdCrypto));
}

/**
 * `newId` with an explicit crypto source: randomUUID when it is a function, else a v4 built from
 * getRandomValues, else a v4 built from Math.random. Exported for tests.
 */
export function newIdWith(source: IdCrypto | undefined): string {
  if (source && typeof source.randomUUID === "function") {
    try {
      // Call as a method: a detached randomUUID throws "Illegal invocation".
      return source.randomUUID();
    } catch {
      // Fall through to getRandomValues.
    }
  }
  const bytes = new Uint8Array(16);
  let filled = false;
  if (source && typeof source.getRandomValues === "function") {
    try {
      source.getRandomValues(bytes);
      filled = true;
    } catch {
      // Fall through to Math.random.
    }
  }
  if (!filled) {
    for (let i = 0; i < bytes.length; i += 1) bytes[i] = Math.floor(Math.random() * 256);
  }
  return formatUuidV4(bytes);
}

const HEX = Array.from({ length: 256 }, (_, i) => i.toString(16).padStart(2, "0"));

function formatUuidV4(bytes: Uint8Array): string {
  bytes[6] = (bytes[6]! & 0x0f) | 0x40; // version 4
  bytes[8] = (bytes[8]! & 0x3f) | 0x80; // RFC 4122 variant
  let out = "";
  for (let i = 0; i < 16; i += 1) {
    if (i === 4 || i === 6 || i === 8 || i === 10) out += "-";
    out += HEX[bytes[i]!];
  }
  return out;
}
