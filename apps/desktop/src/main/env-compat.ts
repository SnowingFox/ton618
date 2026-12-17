/**
 * TON-187: the environment prefix was renamed TON618_* -> GALAXIA_*. applyLegacyEnv copies
 * each TON618_<X> whose GALAXIA_<X> is unset into the process environment and logs one
 * deprecation line, so existing launch scripts and dev setups keep working. Pure helper
 * normalizeLegacyEnv is unit-tested without touching process.env.
 */

export const ENV_PREFIX = "GALAXIA_";
export const LEGACY_ENV_PREFIX = "TON618_";

/** Returns a copy of env where GALAXIA_<X> is taken from TON618_<X> when unset, plus the legacy names used. */
export function normalizeLegacyEnv(env: NodeJS.ProcessEnv): {
  env: NodeJS.ProcessEnv;
  legacy: string[];
} {
  const out: NodeJS.ProcessEnv = { ...env };
  const legacy: string[] = [];
  for (const name of Object.keys(env)) {
    if (!name.startsWith(LEGACY_ENV_PREFIX) || name.length === LEGACY_ENV_PREFIX.length) continue;
    const newName = ENV_PREFIX + name.slice(LEGACY_ENV_PREFIX.length);
    if (out[newName] !== undefined) continue;
    const value = env[name];
    if (value === undefined) continue;
    out[newName] = value;
    legacy.push(name);
  }
  legacy.sort();
  return { env: out, legacy };
}

let warned = false;

/** Applies normalizeLegacyEnv to process.env in place (call first thing in main). */
export function applyLegacyEnv(env: NodeJS.ProcessEnv = process.env): string[] {
  const { env: normalized, legacy } = normalizeLegacyEnv(env);
  for (const name of legacy) {
    env[ENV_PREFIX + name.slice(LEGACY_ENV_PREFIX.length)] = normalized[ENV_PREFIX + name.slice(LEGACY_ENV_PREFIX.length)];
  }
  if (legacy.length > 0 && !warned) {
    warned = true;
    console.warn(
      `deprecated: TON618_* environment variables are renamed to GALAXIA_*; still reading ${legacy.join(", ")} for this release (update your config)`,
    );
  }
  return legacy;
}
