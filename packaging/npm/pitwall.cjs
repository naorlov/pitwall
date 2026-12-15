#!/usr/bin/env node
// Runs the pitwall binary of the platform package npm installed beside this one, as esbuild does.
const { spawnSync } = require("node:child_process");
const path = require("node:path");

const platform = `${process.platform}-${process.arch}`;
let dir;
try {
  dir = path.dirname(require.resolve(`@naorlov/pitwall-${platform}/package.json`));
} catch {
  console.error(`pitwall has no build for ${platform}: it runs on Linux and macOS, on x64 and arm64.`);
  console.error("If npm skipped optional dependencies, install again without --omit=optional.");
  process.exit(1);
}
const run = spawnSync(path.join(dir, "build", "pitwall"), process.argv.slice(2), { stdio: "inherit" });
if (run.error) {
  console.error(`pitwall: ${run.error.message}`);
  process.exit(1);
}
if (run.signal) {
  process.kill(process.pid, run.signal);
}
process.exit(run.status ?? 1);
