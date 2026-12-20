export type CanAdoptNode = (nodeId: string) => Promise<boolean>;

/**
 * Builds the ownership/visibility predicate used before Desktop adopts a CLI-installed
 * `ton618-daemon` background service. A CLI pairing may be adopted only when `/api/devices`
 * confirms the node exists for the signed-in session and is either shared or owned by the
 * signed-in user. Fails closed on missing token, HTTP error, or network error.
 */
export function createCanAdoptChecker(options: {
  remote: string;
  token: string | undefined;
  userId: string | undefined;
  fetchImpl: typeof globalThis.fetch;
}): CanAdoptNode {
  return async (nodeId: string): Promise<boolean> => {
    if (!options.token || !nodeId) return false;
    try {
      const res = await options.fetchImpl(`${options.remote}/api/devices`, {
        headers: { Authorization: `Bearer ${options.token}` },
      });
      if (!res.ok) return false;
      const devices = (await res.json()) as Array<{
        nodeId?: unknown;
        ownerUserId?: unknown;
        access?: unknown;
      }>;
      const dev = Array.isArray(devices)
        ? devices.find((d) => d.nodeId === nodeId)
        : undefined;
      if (!dev) return false;
      return (
        dev.access === "shared" ||
        !options.userId ||
        dev.ownerUserId === options.userId
      );
    } catch {
      return false;
    }
  };
}
