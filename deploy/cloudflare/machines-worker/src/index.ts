// Worker entry. workerd treats every export of this module as a handler or a class, so it only
// exports the fetch handler and the Durable Object classes; the router lives in ./router.
import { handle } from "./router";
import type { Env } from "./types";

export { MachineSandbox } from "./machine";
export { Registry } from "./registry";

export default {
  fetch: (request, env) => handle(request, env),
} satisfies ExportedHandler<Env>;
