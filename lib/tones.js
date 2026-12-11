

export const color = (process.stdout.isTTY || Boolean(process.env.FORCE_COLOR)) && !process.env.NO_COLOR;

const sgr = (code) => (s) => (color ? `\x1b[${code}m${s}\x1b[0m` : String(s));

export const c = {
  bold: sgr("1"),
  dim: sgr("2"),
  italic: sgr("3"),
  red: sgr("38;5;203"),
  green: sgr("38;5;114"),
  yellow: sgr("38;5;221"),
  blue: sgr("38;5;111"),
  purple: sgr("38;5;176"),
  gray: sgr("38;5;244"),
  white: sgr("38;5;255"),
  pill: (fg, bg) => sgr(`1;38;5;${fg};48;5;${bg}`),
};

export const TONE = {
  you: { fg: c.yellow, bar: 221, label: "NEEDS YOU" },
  broken: { fg: c.red, bar: 203, label: "BROKEN" },
  ready: { fg: c.green, bar: 114, label: "READY" },
  busy: { fg: c.blue, bar: 111, label: "IN PROGRESS" },
  waiting: { fg: c.purple, bar: 176, label: "WAITING" },
  idle: { fg: c.gray, bar: 240, label: "IDLE" },
  done: { fg: c.green, bar: 65, label: "DONE" },
};

export const TONE_ORDER = ["you", "broken", "ready", "busy", "waiting", "idle", "done"];
