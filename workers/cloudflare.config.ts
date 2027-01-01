import { existsSync, readFileSync } from "node:fs";
import { bindings, defineConfig, exports } from "cf/config";

// Keep the deployment hostname outside source control and release archives.
const local = new URL("./deployment.local.json", import.meta.url);
const settings = existsSync(local) ? JSON.parse(readFileSync(local, "utf8")) : {};
const domain = process.env.RA_WORKER_DOMAIN || settings.domain;
const team = process.env.RA_ACCESS_TEAM || settings.accessTeam;
const audience = process.env.RA_ACCESS_AUD || settings.accessAud;
if (team || audience) {
  if (!/^[a-z0-9][a-z0-9-]{0,62}$/.test(team ?? "") || !audience) {
    throw new Error("MCP 需要同时设置 accessTeam（不含域名后缀）和 accessAud");
  }
}
const name = "remoteagent-ws-entry";

export default defineConfig({
  worker: {
    name,
    entrypoint: "src/index.ts",
    compatibilityDate: "2026-12-01",
    compatibilityFlags: ["nodejs_compat"],
    domains: domain ? [domain] : [],
    workersDev: false,
    previewUrls: false,
    observability: { enabled: false },
    env: {
      ACCESS_TOKEN: bindings.secret(),
      ...(settings.ownerOnly || domain==="ra.cocoseek.xyz" ? {OWNER_ONLY: bindings.text("true")} : {}),
      ...(settings.oracleURL ? {
        ORACLE_URL: bindings.text(settings.oracleURL),
        ORACLE_KEY: bindings.secret(),
      } : {}),
      HOST_TOKEN: bindings.secret(),
      PAIRS: bindings.durableObject({ worker: name, exportName: "AssistancePair" }),
      DEVICES: bindings.durableObject({ worker: name, exportName: "DeviceHub" }),
      ...(team ? {
        ACCESS_TEAM: bindings.text(team),
        ACCESS_AUD: bindings.text(audience),
        MCP_HOST_TOKEN: bindings.secret(),
      } : {}),
    },
    exports: {
      AssistancePair: exports.durableObject({ storage: "sqlite" }),
      PairDesk: exports.durableObject({ storage: "sqlite" }),
      DeviceHub: exports.durableObject({ storage: "sqlite" }),
    },
  },
});
