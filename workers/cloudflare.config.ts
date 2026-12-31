import { existsSync, readFileSync } from "node:fs";
import { bindings, defineConfig, exports } from "cf/config";

// Keep the deployment hostname outside source control and release archives.
const local = new URL("./deployment.local.json", import.meta.url);
const domain = process.env.RA_WORKER_DOMAIN ||
  (existsSync(local) ? JSON.parse(readFileSync(local, "utf8")).domain : undefined);
const name = "remoteagent-ws-entry";

export default defineConfig({
  worker: {
    name,
    entrypoint: "src/index.ts",
    compatibilityDate: "2026-12-01",
    domains: domain ? [domain] : [],
    workersDev: false,
    previewUrls: false,
    observability: { enabled: false },
    env: {
      ACCESS_TOKEN: bindings.secret(),
      HOST_TOKEN: bindings.secret(),
      PAIRS: bindings.durableObject({ worker: name, exportName: "AssistancePair" }),
    },
    exports: {
      AssistancePair: exports.durableObject({ storage: "sqlite" }),
    },
  },
});
