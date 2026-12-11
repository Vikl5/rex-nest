import { chmodSync, mkdirSync, readFileSync, renameSync, writeFileSync } from "node:fs";
import { CONFIG_DIR, CONFIG_FILE, ENV_FILE, readJSON } from "./config.js";

const writeAtomic = (path, text, mode) => {
  const tmp = `${path}.${process.pid}`;
  writeFileSync(tmp, text, { mode });
  renameSync(tmp, path);
  if (mode) chmodSync(path, mode);
};

const quote = (v) => `'${String(v).replaceAll("'", `'\\''`)}'`;

// Writes the setup screen's choices. `set` and `unset` change top-level keys of config.json
// and leave every other key as it was. `env` sets lines in the env file; an empty value
// removes the line. The env file is readable by you only.
export function saveSettings({ set = {}, unset = [], env = {} }) {
  mkdirSync(CONFIG_DIR, { recursive: true });
  const config = readJSON(CONFIG_FILE);
  for (const k of unset) delete config[k];
  Object.assign(config, set);
  writeAtomic(CONFIG_FILE, `${JSON.stringify(config, null, 2)}\n`);

  const keys = Object.keys(env);
  if (!keys.length) return;
  let lines = [];
  try {
    lines = readFileSync(ENV_FILE, "utf8").split("\n").filter((l, i, all) => l || i < all.length - 1);
  } catch {
    lines = ["# rex-nest secrets, written by the setup screen. Only you can read this file."];
  }
  const keyOf = (l) => /^\s*(?:export\s+)?([A-Za-z_]\w*)=/.exec(l)?.[1];
  for (const k of keys) {
    const line = env[k] ? `export ${k}=${quote(env[k])}` : null;
    const i = lines.findIndex((l) => keyOf(l) === k);
    if (i >= 0) line ? (lines[i] = line) : lines.splice(i, 1);
    else if (line) lines.push(line);
  }
  writeAtomic(ENV_FILE, `${lines.join("\n")}\n`, 0o600);
}
