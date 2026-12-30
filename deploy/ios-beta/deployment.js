export const origin = "https://redline-demo.croutonhq.com";
export const androidOrigin = "https://redline-android-demo.croutonhq.com";
const accountRelay = "https://redline-relay.croutonhq.com";

export function brokerOptions(env) {
  const { REDLINE_DEMO_ACCOUNT_KEY: key, REDLINE_DEMO_ACCOUNT_SESSION: session, REDLINE_DEMO_SIGNING_SEED: seed } = env;
  const account = env.DEMO_MODE === "account";
  const android = env.PUBLIC_ORIGIN === androidOrigin;
  if (android && account) return null;
  if (account ? (!key?.trim() || !session?.trim() || seed) : (env.DEMO_MODE !== "beta" || !seed?.trim() || key || session)) {
    return null;
  }
  return {
    envVars: account ? { REDLINE_DEMO_ACCOUNT_KEY: key.trim(), REDLINE_DEMO_ACCOUNT_SESSION: session.trim() }
      : { REDLINE_DEMO_SIGNING_SEED: seed.trim() },
    entrypoint: [
      "/broker", "--container-listen", "--listen=0.0.0.0:7447", "--public-url=https://container",
      "--trusted-proxies=0.0.0.0/0,::/0",
      "--relay-url=" + (account ? accountRelay : android ? androidOrigin : origin),
      "--max-sessions=" + (account ? "1" : "8"),
      "--sessions-per-client=" + (account ? "1" : "2"),
      "--lifetime=" + (account || android ? "10m" : "30m"),
    ],
  };
}
