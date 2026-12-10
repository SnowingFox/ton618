import { MachineSandbox } from "../src/machine";
import { Registry } from "../src/registry";
import type { Env } from "../src/types";

/** In-memory DurableObjectStorage subset used by the worker. */
export class FakeStorage {
  data = new Map<string, unknown>();
  alarm: number | null = null;

  async get<T>(key: string): Promise<T | undefined> {
    const v = this.data.get(key);
    return v === undefined ? undefined : (structuredClone(v) as T);
  }
  async put(key: string, value: unknown): Promise<void> {
    this.data.set(key, structuredClone(value));
  }
  async delete(key: string): Promise<boolean> {
    return this.data.delete(key);
  }
  async deleteAll(): Promise<void> {
    this.data.clear();
  }
  async list<T>(opts: { prefix?: string; limit?: number; startAfter?: string } = {}): Promise<Map<string, T>> {
    const keys = [...this.data.keys()].filter((k) => (opts.prefix ? k.startsWith(opts.prefix) : true)).sort();
    const out = new Map<string, T>();
    for (const k of keys) {
      if (opts.startAfter !== undefined && k <= opts.startAfter) continue;
      if (opts.limit !== undefined && out.size >= opts.limit) break;
      out.set(k, structuredClone(this.data.get(k)) as T);
    }
    return out;
  }
  async getAlarm(): Promise<number | null> {
    return this.alarm;
  }
  async setAlarm(at: number | Date): Promise<void> {
    this.alarm = typeof at === "number" ? at : at.getTime();
  }
  async deleteAlarm(): Promise<void> {
    this.alarm = null;
  }
}

export interface ExecScript {
  stdout?: string;
  stderr?: string;
  exitCode?: number;
  /** Never exits on its own (until the abort signal fires). */
  hang?: boolean;
}

/** Fake `ctx.container` that records calls and lets tests end the container. */
export class FakeContainer {
  running = false;
  images: Record<string, string> = { machine: "registry.cloudflare.com/acct/machine@sha256:abc" };
  startCalls: ContainerStartupOptions[] = [];
  destroyCalls: unknown[] = [];
  inactivityTimeouts: number[] = [];
  snapshotCalls: (ContainerSnapshotOptions | undefined)[] = [];
  execCalls: { cmd: string[]; options?: ContainerExecOptions }[] = [];
  snapshotError: Error | null = null;
  startError: Error | null = null;
  execScript: ExecScript = { stdout: "", exitCode: 0 };
  private labels: Record<string, string> = {};
  private snapshotSeq = 0;
  private exit: { resolve: () => void; reject: (e: unknown) => void } | null = null;
  private exitPromise: Promise<void> | null = null;

  start(options?: ContainerStartupOptions): void {
    if (this.running) throw new Error("container is already running");
    if (this.startError) throw this.startError;
    this.startCalls.push(structuredClone(options ?? {}) as ContainerStartupOptions);
    this.labels = { ...(options?.labels ?? {}) };
    this.running = true;
    this.exitPromise = new Promise<void>((resolve, reject) => {
      this.exit = { resolve, reject };
    });
    // Unobserved rejections would fail the test run.
    this.exitPromise.catch(() => {});
  }

  monitor(): Promise<void> {
    if (!this.exitPromise) throw new Error("no container");
    return this.exitPromise;
  }

  async destroy(error?: unknown): Promise<void> {
    this.destroyCalls.push(error);
    if (!this.running) return;
    this.running = false;
    if (error === undefined) this.exit?.resolve();
    else this.exit?.reject(error);
  }

  /** Simulates the main process exiting (code 0 resolves monitor, others reject). */
  processExit(code: number): void {
    this.running = false;
    if (code === 0) this.exit?.resolve();
    else this.exit?.reject(Object.assign(new Error(`exited with ${code}`), { exitCode: code }));
  }

  /** Simulates Cloudflare stopping the instance while the Durable Object was not watching. */
  vanish(): void {
    this.running = false;
  }

  signal(_signo: number): void {}

  getTcpPort(_port: number): Fetcher {
    throw new Error("not used");
  }

  async setInactivityTimeout(ms: number | bigint): Promise<void> {
    this.inactivityTimeouts.push(Number(ms));
  }

  async snapshotContainer(options?: ContainerSnapshotOptions): Promise<ContainerSnapshot> {
    if (!this.running) throw new Error("container is not running");
    this.snapshotCalls.push(options);
    if (this.snapshotError) throw this.snapshotError;
    this.snapshotSeq++;
    const snap: ContainerSnapshot = { id: `snap-${this.snapshotSeq}`, size: 1000 * this.snapshotSeq };
    if (options?.name) snap.name = options.name;
    return snap;
  }

  async exec(cmd: string[], options?: ContainerExecOptions): Promise<ExecProcess> {
    if (!this.running) throw new Error("container is not running");
    this.execCalls.push({ cmd, ...(options ? { options } : {}) });
    const script = this.execScript;
    const enc = new TextEncoder();
    const stream = (text: string) =>
      new ReadableStream<Uint8Array>({
        start(c) {
          if (text) c.enqueue(enc.encode(text));
          c.close();
        },
      });
    const exitCode = script.hang
      ? new Promise<number>((resolve) => options?.signal?.addEventListener("abort", () => resolve(137)))
      : Promise.resolve(script.exitCode ?? 0);
    return {
      stdin: null,
      stdout: stream(script.stdout ?? ""),
      stderr: stream(script.stderr ?? ""),
      pid: 42,
      isPty: false,
      exitCode,
      output: async () => {
        throw new Error("not used");
      },
      kill: () => {},
      resize: () => {},
    };
  }

  async inspect(): Promise<ContainerInfo | null> {
    return this.running ? { image: "", labels: { ...this.labels } } : null;
  }

  async interceptOutboundHttp(): Promise<void> {}
  async interceptAllOutboundHttp(): Promise<void> {}
  async interceptOutboundHttps(): Promise<void> {}
}

export class FakeCtx {
  storage = new FakeStorage();
  waits: Promise<unknown>[] = [];
  id: { name: string; toString(): string };
  constructor(
    name: string,
    public container: FakeContainer | undefined = new FakeContainer(),
  ) {
    this.id = { name, toString: () => `id-${name}` };
  }
  waitUntil(p: Promise<unknown>): void {
    this.waits.push(p);
  }
  async blockConcurrencyWhile<T>(fn: () => Promise<T>): Promise<T> {
    const p = fn();
    this.waits.push(p);
    return p;
  }
  /** Settles everything passed to waitUntil/blockConcurrencyWhile so far. */
  async drain(): Promise<void> {
    while (this.waits.length) {
      const batch = this.waits.splice(0);
      await Promise.allSettled(batch);
    }
  }
}

/** A worker environment whose namespaces hand out in-process Durable Objects. */
export class FakeWorld {
  sandboxes = new Map<string, { ctx: FakeCtx; obj: MachineSandbox }>();
  registry: { ctx: FakeCtx; obj: Registry } | null = null;
  env: Env;

  constructor(vars: Partial<Env> = {}) {
    const world = this;
    this.env = {
      TON618_CF_TOKEN: "secret-token",
      ...vars,
      MACHINES: {
        getByName: (name: string) => world.sandbox(name).obj,
      } as unknown as Env["MACHINES"],
      REGISTRY: {
        getByName: (_name: string) => world.registryObj().obj,
      } as unknown as Env["REGISTRY"],
    };
  }

  sandbox(name: string): { ctx: FakeCtx; obj: MachineSandbox } {
    let s = this.sandboxes.get(name);
    if (!s) {
      const ctx = new FakeCtx(name);
      s = { ctx, obj: new MachineSandbox(ctx as unknown as DurableObjectState, this.env) };
      this.sandboxes.set(name, s);
    }
    return s;
  }

  /** Simulates a Durable Object restart (deploy/eviction): same storage and container, new object. */
  restart(name: string): { ctx: FakeCtx; obj: MachineSandbox } {
    const prev = this.sandbox(name);
    const obj = new MachineSandbox(prev.ctx as unknown as DurableObjectState, this.env);
    const s = { ctx: prev.ctx, obj };
    this.sandboxes.set(name, s);
    return s;
  }

  registryObj(): { ctx: FakeCtx; obj: Registry } {
    if (!this.registry) {
      const ctx = new FakeCtx("index", undefined);
      this.registry = { ctx, obj: new Registry(ctx as unknown as DurableObjectState, this.env) };
    }
    return this.registry;
  }
}

export function req(method: string, path: string, body?: unknown, token: string | null = "secret-token"): Request {
  const headers = new Headers();
  if (token !== null) headers.set("authorization", `Bearer ${token}`);
  if (body !== undefined) headers.set("content-type", "application/json");
  const init: RequestInit = { method, headers };
  if (body !== undefined) init.body = typeof body === "string" ? body : JSON.stringify(body);
  return new Request(`https://machines.example${path}`, init);
}
