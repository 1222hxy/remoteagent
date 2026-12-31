import { readFileSync } from "node:fs";
import { bindings, defineConfig, triggers } from "cf/config";

// Deploy this project independently of the terminal Worker and its secrets.
const domain = process.env.RA_DOWNLOAD_DOMAIN;
if (!domain || !/^[a-z0-9-]+(\.[a-z0-9-]+)+$/.test(domain)) {
  throw new Error("Set RA_DOWNLOAD_DOMAIN to a proxied hostname without a scheme or path.");
}

// Embed reviewed files at build time. Never construct scripts from request data.
function installer(file: string) {
  const script = readFileSync(new URL(file, import.meta.url), "utf8")
    .replaceAll("\r\n", "\n")
    .replaceAll("https://ra.cocoseek.xyz/dl/", `https://${domain}/dl/`);
  return bindings.text(script);
}

export default defineConfig({
  worker: {
    name: "remoteagent-downloads",
    entrypoint: "index.ts",
    compatibilityDate: "2026-12-01",
    workersDev: false,
    previewUrls: false,
    observability: { enabled: false },
    env: {
      INSTALL_PS: installer("./install.ps1"),
      INSTALL_SH: installer("./install.sh"),
    },
    triggers: [triggers.fetch({ pattern: `${domain}/dl/*` })],
  },
});
