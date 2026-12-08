import os from "node:os";
import path from "node:path";

// The saved sign-in lives outside the repository: it is a real session.
export const authFile =
  process.env.SMOKE_AUTH_FILE || path.join(os.homedir(), ".config", "omnia-demo", "smoke-auth.json");

// Every kubectl names the cluster explicitly (KUBE_CONTEXT, from site.yaml).
export function kubeContext() {
  const ctx = process.env.KUBE_CONTEXT;
  if (!ctx) throw new Error("KUBE_CONTEXT is not set: run the smoke test with `make smoke`");
  return ctx;
}
