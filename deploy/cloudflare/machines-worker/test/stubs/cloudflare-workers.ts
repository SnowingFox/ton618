// Node stand-in for the `cloudflare:workers` module (aliased in vitest.config.ts). Only the
// DurableObject base class is needed: it stores ctx and env like the real one.
export class DurableObject<Env = unknown> {
  protected ctx: DurableObjectState;
  protected env: Env;
  constructor(ctx: DurableObjectState, env: Env) {
    this.ctx = ctx;
    this.env = env;
  }
}
