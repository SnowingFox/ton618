import { randomBytes, timingSafeEqual } from "node:crypto";
import { parseInAppAuthCallback, parseTon618DeepLink, type Ton618DeepLink } from "./security";
import { EventEmitter } from "node:events";
import {
  chmodSync,
  existsSync,
  mkdirSync,
  readFileSync,
  writeFileSync,
} from "node:fs";
import { hostname } from "node:os";
import { dirname, join } from "node:path";
import type { PlatformDesktopConnection } from "@ton618/core";
import type { DaemonStatus, DesktopSignOutResult } from "../shared/ipc-types";
import { DESKTOP_PROFILE, normalizeDesktopProtocol } from "../shared/profile";
import { createCanAdoptChecker, type CanAdoptNode } from "./daemon-adoption";

/** The server this build signs in to by default (its build profile, TON-190). */
export const DEFAULT_REMOTE_URL = DESKTOP_PROFILE.serverUrl;
const NONCE_TTL_MS = 15 * 60 * 1000;
const EXCHANGE_TIMEOUT_MS = 15_000;
const LOGOUT_TIMEOUT_MS = 5_000;

function deriveWsBaseUrl(apiBaseUrl: string): string {
  const clean = apiBaseUrl.replace(/\/+$/, "");
  if (clean.startsWith("https://")) {
    return `wss://${clean.slice("https://".length)}`;
  }
  if (clean.startsWith("http://")) {
    return `ws://${clean.slice("http://".length)}`;
  }
  return clean;
}

export interface StoredConnectionConfig {
  mode: "local" | "remote";
  remoteUrl: string;
  fingerprint: string;
  userId?: string;
  nodeId?: string;
  sessionCiphertext?: string;
  nodeTokenCiphertext?: string;
  /**
   * TON-143 / audit R3: whether this computer may be added as a device of the signed-in account.
   * Undefined until the person answers once ("Add this Mac"); sign-in alone never adds it.
   * Saved per server: switching servers asks again.
   */
  addComputer?: boolean;
}

export interface SafeStorageLike {
  isEncryptionAvailable(): boolean;
  encryptString(plainText: string): Buffer;
  decryptString(encrypted: Buffer): string;
}

export interface DaemonControllerLike {
  getStatus(): DaemonStatus;
  connectRemote(
    wsUrl: string,
    nodeToken: string,
    options?: { nodeId?: string; workspaceId?: string; canAdopt?: CanAdoptNode },
  ): Promise<DaemonStatus>;
  stop(): Promise<DaemonStatus>;
  /** TON-143: adopt a background service the CLI installed for this server. */
  adoptExisting?(
    wsUrl: string,
    canAdopt?: CanAdoptNode,
  ): Promise<{ nodeId: string } | null>;
  /** TON-143: sign-out removes the desktop's own background service and pairing. */
  removeService?(serverUrl?: string): Promise<void>;
  /** TON-143: leaving remote mode stops the desktop's own background service. */
  stopService?(serverUrl?: string): Promise<void>;
}

export interface AuthManagerOptions {
  userDataDir: string;
  daemonManager: DaemonControllerLike;
  defaultRemoteUrl?: string;
  safeStorage?: SafeStorageLike;
  openExternal?: (url: string) => Promise<void>;
  fetchImpl?: typeof globalThis.fetch;
  now?: () => number;
  onModeTransition?: (mode: "local" | "remote") => Promise<void> | void;
  /** Mode of a fresh install (no connection.json yet). Default: the build profile's. */
  defaultMode?: "local" | "remote";
  /** URL scheme accepted for OS deep-link callbacks (null disables OS callbacks). Default: profile's. */
  protocol?: string | null;
}

export interface DeepLinkHandleResult {
  handled: boolean;
  ok: boolean;
  error?: string;
}

export interface EnrollRelayResult {
  ok: boolean;
  nodeId?: string;
  error?: string;
}

interface PendingDesktopNonce {
  nonce: string;
  expiresAt: number;
}

export function normalizeHttpUrl(raw: string | undefined): string | null {
  const trimmed = typeof raw === "string" ? raw.trim() : "";
  if (!trimmed) return null;
  try {
    const parsed = new URL(trimmed);
    if (parsed.protocol !== "http:" && parsed.protocol !== "https:") {
      return null;
    }
    if (!parsed.hostname || parsed.username || parsed.password) {
      return null;
    }
    const cleanPath =
      parsed.pathname === "/" ? "" : parsed.pathname.replace(/\/+$/, "");
    return `${parsed.origin}${cleanPath}`;
  } catch {
    return null;
  }
}

export function constantTimeEqual(a: string, b: string): boolean {
  const bufA = Buffer.from(a, "utf8");
  const bufB = Buffer.from(b, "utf8");
  if (bufA.length !== bufB.length) {
    return false;
  }
  return timingSafeEqual(bufA, bufB);
}

export function isTon618AuthCallbackUrl(
  rawUrl: string,
  protocol: string | null = DESKTOP_PROFILE.protocol,
): boolean {
  const scheme = normalizeDesktopProtocol(protocol);
  if (!scheme) return false;
  try {
    const parsed = new URL(rawUrl.trim());
    if (parsed.protocol !== `${scheme}:`) return false;
    const host = parsed.hostname.toLowerCase();
    const path = parsed.pathname.replace(/\/+$/, "");
    return host === "auth" && path === "/callback";
  } catch {
    return false;
  }
}

function effectivePort(u: URL): string {
  if (u.port) return u.port;
  return u.protocol === "https:" || u.protocol === "wss:" ? "443" : "80";
}

function loadElectronSafeStorage(): SafeStorageLike | undefined {
  try {
    // eslint-disable-next-line @typescript-eslint/no-require-imports
    const electron = require("electron") as { safeStorage?: SafeStorageLike };
    return electron?.safeStorage;
  } catch {
    return undefined;
  }
}

function loadElectronOpenExternal(): (url: string) => Promise<void> {
  return async (url: string) => {
    // eslint-disable-next-line @typescript-eslint/no-require-imports
    const electron = require("electron") as {
      shell?: { openExternal: (target: string) => Promise<void> };
    };
    if (!electron?.shell?.openExternal) {
      throw new Error("Electron shell.openExternal is unavailable");
    }
    await electron.shell.openExternal(url);
  };
}

async function parseErrorMessage(response: Response): Promise<string> {
  try {
    const text = await response.text();
    if (!text) return `HTTP ${response.status}`;
    try {
      const parsed = JSON.parse(text) as {
        error?: string | { message?: string };
        message?: string;
      };
      if (typeof parsed.message === "string" && parsed.message.trim()) {
        return parsed.message.trim();
      }
      if (typeof parsed.error === "string" && parsed.error.trim()) {
        return parsed.error.trim();
      }
      if (
        parsed.error &&
        typeof parsed.error === "object" &&
        typeof parsed.error.message === "string" &&
        parsed.error.message.trim()
      ) {
        return parsed.error.message.trim();
      }
    } catch {
      // Fall back to plain body text
    }
    return text.slice(0, 200);
  } catch {
    return `HTTP ${response.status}`;
  }
}

export class AuthManager extends EventEmitter {
  private readonly configPath: string;
  private readonly daemonManager: DaemonControllerLike;
  private readonly defaultRemoteUrl: string;
  private readonly safeStorage?: SafeStorageLike;
  private readonly openExternal: (url: string) => Promise<void>;
  private readonly fetchImpl: typeof globalThis.fetch;
  private readonly now: () => number;
  private readonly onModeTransition?: (
    mode: "local" | "remote",
  ) => Promise<void> | void;

  private state: StoredConnectionConfig;
  private sessionToken: string | undefined;
  private nodeToken: string | undefined;
  private pendingNonce: PendingDesktopNonce | null = null;
  private readonly defaultMode: "local" | "remote";
  private readonly protocol: string | null;

  constructor(options: AuthManagerOptions) {
    super();
    this.configPath = join(options.userDataDir, "connection.json");
    this.daemonManager = options.daemonManager;
    this.defaultRemoteUrl =
      normalizeHttpUrl(
        options.defaultRemoteUrl ?? process.env.TON618_REMOTE_URL,
      ) ?? DEFAULT_REMOTE_URL;
    this.safeStorage = options.safeStorage ?? loadElectronSafeStorage();
    this.openExternal = options.openExternal ?? loadElectronOpenExternal();
    this.fetchImpl = options.fetchImpl ?? globalThis.fetch.bind(globalThis);
    this.now = options.now ?? (() => Date.now());
    this.onModeTransition = options.onModeTransition;
    this.defaultMode = options.defaultMode ?? DESKTOP_PROFILE.defaultMode;
    this.protocol = options.protocol === undefined ? DESKTOP_PROFILE.protocol : options.protocol;

    this.state = {
      mode: this.defaultMode,
      remoteUrl: this.defaultRemoteUrl,
      fingerprint: "",
    };
    this.load();
  }

  private encryptSecret(plaintext: string): string {
    try {
      if (this.safeStorage?.isEncryptionAvailable()) {
        const encrypted = this.safeStorage.encryptString(plaintext);
        return `enc:${encrypted.toString("base64")}`;
      }
    } catch (err) {
      console.warn("[ton618:auth] safeStorage encryption failed; using fallback:", err);
    }
    return `plain:${Buffer.from(plaintext, "utf8").toString("base64")}`;
  }

  private decryptSecret(ciphertext: string | undefined): string | undefined {
    if (!ciphertext || typeof ciphertext !== "string") return undefined;
    try {
      if (ciphertext.startsWith("enc:")) {
        if (!this.safeStorage?.isEncryptionAvailable()) {
          return undefined;
        }
        const buf = Buffer.from(ciphertext.slice("enc:".length), "base64");
        const decrypted = this.safeStorage.decryptString(buf).trim();
        return decrypted || undefined;
      }
      if (ciphertext.startsWith("plain:")) {
        const decoded = Buffer.from(
          ciphertext.slice("plain:".length),
          "base64",
        )
          .toString("utf8")
          .trim();
        return decoded || undefined;
      }
      // Legacy/unprefixed base64 safeStorage ciphertext
      if (this.safeStorage?.isEncryptionAvailable()) {
        const buf = Buffer.from(ciphertext, "base64");
        const decrypted = this.safeStorage.decryptString(buf).trim();
        return decrypted || undefined;
      }
    } catch (err) {
      console.warn("[ton618:auth] failed to decrypt stored token:", err);
    }
    return undefined;
  }

  private load(): void {
    let parsed: Partial<StoredConnectionConfig> | null = null;
    if (existsSync(this.configPath)) {
      try {
        const raw = readFileSync(this.configPath, "utf8");
        const candidate = JSON.parse(raw) as unknown;
        if (candidate && typeof candidate === "object") {
          parsed = candidate as Partial<StoredConnectionConfig>;
        }
      } catch (err) {
        console.warn("[ton618:auth] failed to read connection.json:", err);
      }
    }

    const mode: "local" | "remote" =
      parsed?.mode === "remote" || parsed?.mode === "local" ? parsed.mode : this.defaultMode;
    const remoteUrl =
      normalizeHttpUrl(parsed?.remoteUrl) ?? this.defaultRemoteUrl;
    const existingFp =
      typeof parsed?.fingerprint === "string" ? parsed.fingerprint.trim() : "";
    const fingerprint = existingFp || randomBytes(16).toString("hex");

    const sessionCiphertext =
      typeof parsed?.sessionCiphertext === "string"
        ? parsed.sessionCiphertext
        : undefined;
    const nodeTokenCiphertext =
      typeof parsed?.nodeTokenCiphertext === "string"
        ? parsed.nodeTokenCiphertext
        : undefined;

    this.state = {
      mode,
      remoteUrl,
      fingerprint,
      ...(typeof parsed?.userId === "string" && parsed.userId.trim()
        ? { userId: parsed.userId.trim() }
        : {}),
      ...(typeof parsed?.nodeId === "string" && parsed.nodeId.trim()
        ? { nodeId: parsed.nodeId.trim() }
        : {}),
      ...(sessionCiphertext ? { sessionCiphertext } : {}),
      ...(nodeTokenCiphertext ? { nodeTokenCiphertext } : {}),
      // A computer enrolled before TON-143 was added on purpose (it has a node token).
      ...(typeof parsed?.addComputer === "boolean"
        ? { addComputer: parsed.addComputer }
        : nodeTokenCiphertext
          ? { addComputer: true }
          : {}),
    };

    this.sessionToken = this.decryptSecret(sessionCiphertext);
    this.nodeToken = this.decryptSecret(nodeTokenCiphertext);

    // Persist generated fingerprint on first launch so device enrollment is idempotent.
    if (!existingFp) {
      this.save();
    }
  }

  private save(): void {
    try {
      mkdirSync(dirname(this.configPath), { recursive: true, mode: 0o700 });
      const payload = `${JSON.stringify(this.state, null, 2)}\n`;
      writeFileSync(this.configPath, payload, { encoding: "utf8", mode: 0o600 });
      try {
        chmodSync(this.configPath, 0o600);
      } catch {
        // Windows does not enforce POSIX chmod modes.
      }
    } catch (err) {
      console.warn("[ton618:auth] failed to save connection.json:", err);
    }
  }

  getMode(): "local" | "remote" {
    return this.state.mode;
  }

  getRemoteUrl(): string {
    return this.state.remoteUrl;
  }

  getFingerprint(): string {
    return this.state.fingerprint;
  }

  getSessionToken(): string | undefined {
    return this.sessionToken;
  }

  getNodeToken(): string | undefined {
    return this.nodeToken;
  }

  isSignedIn(): boolean {
    return Boolean(this.sessionToken);
  }

  activeApiBaseUrl(localServerUrl: string): string {
    if (this.state.mode === "remote") {
      const valid = normalizeHttpUrl(this.state.remoteUrl);
      if (valid) return valid;
    }
    return localServerUrl.replace(/\/+$/, "");
  }

  activeWsBaseUrl(localWsBaseUrl: string): string {
    if (this.state.mode === "remote") {
      const valid = normalizeHttpUrl(this.state.remoteUrl);
      if (valid) return deriveWsBaseUrl(valid);
    }
    return localWsBaseUrl.replace(/\/+$/, "");
  }

  /**
   * Whether `rawUrl` targets the configured remote server (HTTP/HTTPS or WS/WSS).
   * Enforces exact host + effective port and forbids sending HTTPS tokens over plaintext HTTP/WS.
   */
  isRemoteServerRequest(rawUrl: string): boolean {
    if (this.state.mode !== "remote") return false;
    const remote = normalizeHttpUrl(this.state.remoteUrl);
    if (!remote) return false;
    try {
      const target = new URL(rawUrl);
      const expected = new URL(remote);
      const expectedSecure = expected.protocol === "https:";
      const targetSecure =
        target.protocol === "https:" || target.protocol === "wss:";
      const targetPlain =
        target.protocol === "http:" || target.protocol === "ws:";
      if (expectedSecure ? !targetSecure : !targetPlain) {
        return false;
      }
      return (
        target.hostname.toLowerCase() === expected.hostname.toLowerCase() &&
        effectivePort(target) === effectivePort(expected)
      );
    } catch {
      return false;
    }
  }

  getConnection(): PlatformDesktopConnection {
    const daemonStatus = this.daemonManager.getStatus();
    return {
      mode: this.state.mode,
      remoteUrl: this.state.remoteUrl,
      signedIn: Boolean(this.sessionToken),
      ...(this.state.userId ? { userId: this.state.userId } : {}),
      ...(this.state.nodeId ? { nodeId: this.state.nodeId } : {}),
      ...(this.state.mode === "remote"
        ? { relayOnline: daemonStatus.connected }
        : {}),
      ...(this.enrollPending() ? { enrollPending: true } : {}),
    };
  }

  /**
   * TON-143 / audit R3: signed in to a server, but the person has not yet said whether this
   * computer should be one of their devices. The app asks once ("Add this Mac").
   */
  enrollPending(): boolean {
    return (
      this.state.mode === "remote" &&
      Boolean(this.sessionToken) &&
      this.state.addComputer === undefined &&
      !this.nodeToken
    );
  }

  /** The person answered "not now": stop asking until they add it from Devices. */
  declineEnroll(): void {
    this.state.addComputer = false;
    this.save();
    this.emit("auth-changed");
  }

  async setConnection(input: {
    mode: "local" | "remote";
    remoteUrl?: string;
  }): Promise<void> {
    if (input.mode !== "local" && input.mode !== "remote") {
      throw new Error(`Invalid connection mode: ${String(input.mode)}`);
    }

    let nextRemoteUrl = this.state.remoteUrl;
    if (input.remoteUrl !== undefined) {
      const normalized = normalizeHttpUrl(input.remoteUrl);
      if (!normalized) {
        throw new Error(
          "Remote server URL must be a valid http:// or https:// URL",
        );
      }
      nextRemoteUrl = normalized;
    } else if (input.mode === "remote" && !normalizeHttpUrl(nextRemoteUrl)) {
      throw new Error(
        "Remote server URL must be a valid http:// or https:// URL",
      );
    }

    const previousRemoteUrl = normalizeHttpUrl(this.state.remoteUrl);
    const remoteUrlChanged = nextRemoteUrl !== this.state.remoteUrl;
    const modeChanged = input.mode !== this.state.mode;

    if (remoteUrlChanged) {
      // Never reuse credentials issued by a different server.
      this.sessionToken = undefined;
      this.nodeToken = undefined;
      this.pendingNonce = null;
      delete this.state.sessionCiphertext;
      delete this.state.nodeTokenCiphertext;
      delete this.state.userId;
      delete this.state.nodeId;
      delete this.state.addComputer;
    }

    this.state.mode = input.mode;
    this.state.remoteUrl = nextRemoteUrl;
    this.save();

    if (modeChanged || remoteUrlChanged) {
      // The desktop's own service must not keep serving the old server (TON-143).
      if (remoteUrlChanged) await this.daemonManager.removeService?.(previousRemoteUrl ?? undefined).catch(() => undefined);
      else if (input.mode === "local") await this.daemonManager.stopService?.(previousRemoteUrl ?? undefined).catch(() => undefined);
      await this.daemonManager.stop();
      await this.onModeTransition?.(input.mode);
      if (input.mode === "remote" && this.sessionToken) {
        void this.startSavedRelayOrEnroll();
      }
    }

    this.emit("auth-changed");
  }

  async startBrowserSignIn(): Promise<void> {
    const remote = normalizeHttpUrl(this.state.remoteUrl);
    if (!remote) {
      throw new Error(
        "Remote server URL must be a valid http:// or https:// URL",
      );
    }
    const nonce = randomBytes(24).toString("hex");
    this.pendingNonce = {
      nonce,
      expiresAt: this.now() + NONCE_TTL_MS,
    };
    const signInUrl = `${remote}/signin?desktop_nonce=${encodeURIComponent(nonce)}`;
    await this.openExternal(signInUrl);
  }

  /**
   * In-app sign-in (TON-190): the app's own sign-in page (password, email code) asks for a
   * nonce, sends it with the credentials, and hands the `ton618://auth/callback` URL the server
   * answers back through completeInAppSignIn. Same one-time code + nonce exchange as the
   * browser flow, without leaving the app or needing the URL scheme registered.
   */
  beginInAppSignIn(): string {
    const nonce = randomBytes(24).toString("hex");
    this.pendingNonce = { nonce, expiresAt: this.now() + NONCE_TTL_MS };
    return nonce;
  }

  async completeInAppSignIn(rawUrl: string): Promise<DeepLinkHandleResult> {
    if (typeof rawUrl !== "string") return { handled: false, ok: false, error: "Invalid callback URL" };
    const link = parseInAppAuthCallback(rawUrl, this.protocol);
    if (!link) return { handled: true, ok: false, error: "Invalid callback URL" };
    return this.exchangeAuthCallback(link);
  }

  async handleDeepLink(rawUrl: string): Promise<DeepLinkHandleResult> {
    if (!isTon618AuthCallbackUrl(rawUrl, this.protocol)) return { handled: false, ok: false };
    const link = parseTon618DeepLink(rawUrl, this.protocol);
    if (!link) return { handled: true, ok: false, error: "Invalid callback URL" };
    return this.exchangeAuthCallback(link);
  }

  private async exchangeAuthCallback(link: Ton618DeepLink): Promise<DeepLinkHandleResult> {
    const { code, nonce } = link;
    if (!code || !nonce) {
      return {
        handled: true,
        ok: false,
        error: "Missing sign-in code or nonce",
      };
    }

    if (!this.pendingNonce) {
      return {
        handled: true,
        ok: false,
        error: "No pending desktop sign-in request",
      };
    }

    if (this.now() > this.pendingNonce.expiresAt) {
      this.pendingNonce = null;
      return {
        handled: true,
        ok: false,
        error: "Desktop sign-in request expired",
      };
    }

    // Constant-time comparison; intentionally do NOT wipe pendingNonce on mismatch.
    if (!constantTimeEqual(nonce, this.pendingNonce.nonce)) {
      return {
        handled: true,
        ok: false,
        error: "Desktop sign-in nonce mismatch",
      };
    }

    const remote = normalizeHttpUrl(this.state.remoteUrl);
    if (!remote) {
      return {
        handled: true,
        ok: false,
        error: "Remote server URL is invalid",
      };
    }

    const controller = new AbortController();
    const timer = setTimeout(() => controller.abort(), EXCHANGE_TIMEOUT_MS);
    try {
      const response = await this.fetchImpl(
        `${remote}/api/auth/desktop/exchange`,
        {
          method: "POST",
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify({ code, nonce }),
          signal: controller.signal,
        },
      );
      if (!response.ok) {
        const msg = await parseErrorMessage(response);
        return { handled: true, ok: false, error: msg };
      }

      const data = (await response.json()) as {
        sessionToken?: unknown;
        user?: { id?: unknown };
      };
      const sessionToken =
        typeof data.sessionToken === "string" ? data.sessionToken.trim() : "";
      if (!sessionToken) {
        return {
          handled: true,
          ok: false,
          error: "Server did not return a session token",
        };
      }

      const userId =
        data.user && typeof data.user.id === "string" && data.user.id.trim()
          ? data.user.id.trim()
          : undefined;

      this.pendingNonce = null;
      const modeWasLocal = this.state.mode !== "remote";
      this.state.mode = "remote";
      this.sessionToken = sessionToken;
      this.state.sessionCiphertext = this.encryptSecret(sessionToken);
      if (userId) {
        this.state.userId = userId;
      } else {
        delete this.state.userId;
      }
      this.save();

      if (modeWasLocal) {
        await this.onModeTransition?.("remote");
      }

      // TON-143 / audit R3: signing in never adds this computer by itself. It is added when the
      // person said so before (or says so now via "Add this Mac"), or when the CLI already made
      // it a device of this server (adopted, no second device).
      try {
        await this.startSavedRelayOrEnroll();
      } catch (err) {
        console.warn("[ton618:auth] relay start failed:", err);
      }

      this.emit("auth-changed");
      return { handled: true, ok: true };
    } catch (err) {
      const message =
        err instanceof Error ? err.message : "Desktop sign-in exchange failed";
      return { handled: true, ok: false, error: message };
    } finally {
      clearTimeout(timer);
    }
  }

  /** "Add this Mac": the person asked for it, so remember the answer and add it. */
  async enrollRelay(): Promise<EnrollRelayResult> {
    if (this.state.addComputer !== true) {
      this.state.addComputer = true;
      this.save();
    }
    const adopted = await this.adoptCliService();
    if (adopted) {
      this.emit("auth-changed");
      return { ok: true, nodeId: adopted };
    }
    return this.enrollRelayInternal(true);
  }

  private canAdoptFor(remote: string): CanAdoptNode {
    return createCanAdoptChecker({ remote, token: this.sessionToken, userId: this.state.userId, fetchImpl: this.fetchImpl });
  }

  /**
   * TON-143: the CLI already runs this computer as a device of this server: use it instead of
   * enrolling a second one. Returns its node id.
   */
  private async adoptCliService(): Promise<string | null> {
    const remote = normalizeHttpUrl(this.state.remoteUrl);
    if (!remote || !this.daemonManager.adoptExisting) return null;
    try {
      const adopted = await this.daemonManager.adoptExisting(`${deriveWsBaseUrl(remote)}/ws/nodes`, this.canAdoptFor(remote));
      if (!adopted) return null;
      this.state.nodeId = adopted.nodeId;
      this.save();
      return adopted.nodeId;
    } catch (err) {
      console.warn("[ton618:auth] adopting the CLI service failed:", err);
      return null;
    }
  }

  private async enrollRelayInternal(
    emitOnSuccess: boolean,
  ): Promise<EnrollRelayResult> {
    const remote = normalizeHttpUrl(this.state.remoteUrl);
    if (!remote) {
      return { ok: false, error: "Remote server URL is not configured" };
    }
    if (!this.sessionToken) {
      return { ok: false, error: "Sign in before enrolling this desktop relay" };
    }

    const host = hostname() || "Desktop";
    const controller = new AbortController();
    const timer = setTimeout(() => controller.abort(), EXCHANGE_TIMEOUT_MS);
    try {
      const response = await this.fetchImpl(`${remote}/api/devices/enroll`, {
        method: "POST",
        headers: {
          "Content-Type": "application/json",
          Authorization: `Bearer ${this.sessionToken}`,
        },
        body: JSON.stringify({
          name: host,
          hostname: host,
          os: process.platform,
          arch: process.arch,
          fingerprint: this.state.fingerprint,
        }),
        signal: controller.signal,
      });

      if (!response.ok) {
        const msg = await parseErrorMessage(response);
        return { ok: false, error: msg };
      }

      const data = (await response.json()) as {
        nodeId?: unknown;
        nodeToken?: unknown;
        wsUrl?: unknown;
        workspaceId?: unknown;
      };
      const nodeId = typeof data.nodeId === "string" ? data.nodeId.trim() : "";
      const nodeToken =
        typeof data.nodeToken === "string" ? data.nodeToken.trim() : "";
      const wsUrl =
        typeof data.wsUrl === "string" && data.wsUrl.trim()
          ? data.wsUrl.trim()
          : `${deriveWsBaseUrl(remote)}/ws/nodes`;
      const workspaceId =
        typeof data.workspaceId === "string" && data.workspaceId.trim()
          ? data.workspaceId.trim()
          : undefined;

      if (!nodeId || !nodeToken) {
        return {
          ok: false,
          error: "Server did not return node enrollment credentials",
        };
      }

      this.nodeToken = nodeToken;
      this.state.nodeId = nodeId;
      this.state.nodeTokenCiphertext = this.encryptSecret(nodeToken);
      this.save();

      const daemonStatus = await this.daemonManager.connectRemote(wsUrl, nodeToken, {
        nodeId,
        workspaceId,
        canAdopt: this.canAdoptFor(remote),
      });
      const effectiveNodeId = daemonStatus.nodeId?.trim() || nodeId;
      if (effectiveNodeId !== this.state.nodeId) {
        this.state.nodeId = effectiveNodeId;
        this.save();
      }
      if (emitOnSuccess) this.emit("auth-changed");
      if (daemonStatus.error && !daemonStatus.running) {
        return { ok: false, nodeId: effectiveNodeId, error: daemonStatus.error };
      }
      return { ok: true, nodeId: effectiveNodeId };
    } catch (err) {
      return {
        ok: false,
        error: err instanceof Error ? err.message : String(err),
      };
    } finally {
      clearTimeout(timer);
    }
  }

  async startSavedRelayOrEnroll(): Promise<void> {
    if (this.state.mode !== "remote" || !this.sessionToken) return;
    const remote = normalizeHttpUrl(this.state.remoteUrl);
    if (!remote) return;

    // The CLI service for this server wins: one daemon, one device per computer.
    if (await this.adoptCliService()) {
      if (this.state.addComputer === undefined) {
        this.state.addComputer = true;
        this.save();
      }
      return;
    }
    if (this.state.addComputer !== true) return; // asked once in the app (enrollPending)

    if (this.nodeToken) {
      const wsUrl = `${deriveWsBaseUrl(remote)}/ws/nodes`;
      await this.daemonManager.connectRemote(wsUrl, this.nodeToken, {
        nodeId: this.state.nodeId,
        canAdopt: this.canAdoptFor(remote),
      });
      return;
    }

    await this.enrollRelayInternal(true);
  }

  /**
   * Sign out of the remote server: end the session there (POST /api/auth/logout with the
   * session token as bearer), then forget the tokens and stop the relay. Local credentials are
   * cleared even when the server can't be reached; `revoked` is true only when the server
   * confirmed it ended the session (TON-118), so the UI never claims more than happened.
   */
  async signOut(): Promise<DesktopSignOutResult> {
    const remote = normalizeHttpUrl(this.state.remoteUrl);
    const token = this.sessionToken;
    let revoked = false;
    let error: string | undefined;

    if (remote && token) {
      const controller = new AbortController();
      const timer = setTimeout(() => controller.abort(), LOGOUT_TIMEOUT_MS);
      try {
        const res = await this.fetchImpl(`${remote}/api/auth/logout`, {
          method: "POST",
          headers: {
            Authorization: `Bearer ${token}`,
            "Content-Type": "application/json",
          },
          signal: controller.signal,
        });
        const body = (await res.json().catch(() => null)) as { revoked?: unknown } | null;
        revoked = res.ok && body?.revoked === true;
        if (!revoked) {
          error = res.ok
            ? "The server did not confirm the session ended."
            : `The server answered ${res.status}.`;
        }
      } catch (err) {
        error =
          err instanceof Error && err.name === "AbortError"
            ? "The server did not answer in time."
            : "The server could not be reached.";
      } finally {
        clearTimeout(timer);
      }
    }

    this.sessionToken = undefined;
    this.nodeToken = undefined;
    this.pendingNonce = null;
    delete this.state.sessionCiphertext;
    delete this.state.nodeTokenCiphertext;
    delete this.state.userId;
    delete this.state.nodeId;
    delete this.state.addComputer;
    this.save();

    await this.daemonManager.stop();
    await this.daemonManager.removeService?.(remote ?? undefined).catch((err: unknown) => {
      console.warn("[ton618:auth] removing the background service failed:", err);
    });
    this.emit("auth-changed");
    return error ? { revoked, error } : { revoked };
  }
}
