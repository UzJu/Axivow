// Verify one installed DeepSeek Harness integration state directory.
// Usage: node verify-dsh-state.mjs <state-dir>
import fs from "node:fs";
import path from "node:path";

const state = process.argv[2];
if (!state) throw new Error("state directory required");
const files = fs
  .readdirSync(state)
  .filter((f) => f.startsWith("deepseek-harness-") && f.endsWith(".json"));
if (files.length !== 1) throw new Error("expected one DSH state file, got " + files);
const record = JSON.parse(fs.readFileSync(path.join(state, files[0]), "utf8"));
if (record.mode !== "bundle") throw new Error("mode=" + record.mode);
for (const name of ["package.json", "bridge.json", "index.js", "session.js", "inventory.js", "control.js"]) {
  if (!fs.existsSync(path.join(record.bundle_dir, name))) throw new Error("bundle missing " + name);
}
const bridge = JSON.parse(fs.readFileSync(path.join(record.bundle_dir, "bridge.json"), "utf8"));
if (bridge.inventoryEnabled !== true) throw new Error("inventoryEnabled not set");
if (bridge.controlEnabled !== true) throw new Error("controlEnabled not set");
process.stdout.write(record.bundle_dir + "\n");
