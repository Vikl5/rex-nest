import { closeSync, mkdirSync, openSync, readFileSync, renameSync, unlinkSync, writeFileSync, writeSync } from "node:fs";
import { join } from "node:path";
import { CACHE_DIR } from "./config.js";

export const STATE_DIR = CACHE_DIR;

const SHARED = join(STATE_DIR, "board.json");

const LOCK = join(STATE_DIR, "refresh.lock");

const LOCK_TTL = 90_000;

export const readShared = () => {
  try {
    return JSON.parse(readFileSync(SHARED, "utf8"));
  } catch {
    return null;
  }
};

export const writeShared = (data) => {
  mkdirSync(STATE_DIR, { recursive: true });
  const tmp = `${SHARED}.${process.pid}`;
  writeFileSync(tmp, JSON.stringify(data));
  renameSync(tmp, SHARED);
};

export const lockHolder = () => {
  try {
    const [pid, at] = readFileSync(LOCK, "utf8").split(" ").map(Number);
    if (Date.now() - at > LOCK_TTL) return null;
    process.kill(pid, 0);
    return pid;
  } catch (e) {
    return e.code === "EPERM" ? -1 : null;
  }
};

export const takeLock = () => {
  mkdirSync(STATE_DIR, { recursive: true });
  for (let attempt = 0; attempt < 2; attempt++) {
    try {
      const fd = openSync(LOCK, "wx");
      writeSync(fd, `${process.pid} ${Date.now()}`);
      closeSync(fd);
      return true;
    } catch (e) {
      if (e.code !== "EEXIST" || lockHolder()) return false;
      try {
        unlinkSync(LOCK);
      } catch {}
    }
  }
  return false;
};

export const dropLock = () => {
  try {
    if (readFileSync(LOCK, "utf8").startsWith(`${process.pid} `)) unlinkSync(LOCK);
  } catch {}
};
