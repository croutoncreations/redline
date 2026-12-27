import { Container } from "@cloudflare/containers";
import { brokerOptions } from "./deployment.js";
import { handle, problem } from "./ingress.js";
import relay from "../../relay/src/index.js";
export { RelaySession } from "../../relay/src/session.js";
export { ContainerProxy } from "@cloudflare/containers";

export class DemoBroker extends Container {
  defaultPort = 7447;
  sleepAfter = "35m"; // Longer than every 30-minute lease.
  enableInternet = true;
  constructor(ctx, env) {
    super(ctx, env);
    const options = brokerOptions(env);
    if (!options) throw new Error("Demo broker is not configured");
    this.envVars = options.envVars;
    this.entrypoint = options.entrypoint;
  }
  async fetch(request) {
    const url = new URL(request.url);
    url.protocol = "http:";
    url.host = "container";
    const forwarded = new Request(url, request);
    forwarded.headers.delete("Host");
    const response = await this.containerFetch(forwarded);
    if (response.status >= 500) {
      await response.body?.cancel();
      return problem(503, "demo_unavailable");
    }
    return response;
  }
  onError() { console.warn("demo_broker_container_failed"); }
}
// The relay never needs the demo issuer's private seed; keep it out of the
// relay's request path. (RelaySession objects still receive the Worker env from
// the runtime; moving the broker to its own Worker would remove that too.)
function relayEnv(env) {
  const { REDLINE_DEMO_SIGNING_SEED: _seed, REDLINE_DEMO_ACCOUNT_KEY: _key, REDLINE_DEMO_ACCOUNT_SESSION: _session, ...rest } = env;
  return rest;
}
export default { fetch: (request, env) => handle(request, env, (req, e) => relay.fetch(req, relayEnv(e))) };
