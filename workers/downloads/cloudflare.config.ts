import { defineConfig, triggers } from "cf/config";

// Deploy this project independently of the terminal Worker and its secrets.
const domain = process.env.RA_DOWNLOAD_DOMAIN;
if (!domain || !/^[a-z0-9.-]+$/.test(domain) || !domain.includes(".")) {
  throw new Error("Set RA_DOWNLOAD_DOMAIN to a proxied hostname without a scheme or path.");
}

export default defineConfig({
  worker: {
    name: "remoteagent-downloads",
    entrypoint: "index.ts",
    compatibilityDate: "2026-12-01",
    workersDev: false,
    previewUrls: false,
    observability: { enabled: false },
    triggers: [triggers.fetch({ pattern: `${domain}/dl/*` })],
  },
});
