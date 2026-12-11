import { Canvas } from "./canvas.js";
import { BOXES, S, TONE_STYLE, fit, frameRaw, len } from "./term.js";

const BUCKETS = [
  { key: "done", label: "done", palette: 2, style: S.green, bold: S.bGreen },
  { key: "test", label: "in test", palette: 5, style: S.magenta, bold: S.bMagenta },
  { key: "review", label: "in review", palette: 6, style: S.cyan, bold: S.bCyan },
  { key: "progress", label: "in progress", palette: 4, style: S.blue, bold: S.bBlue },
  { key: "todo", label: "to do", palette: 8, style: S.muted, bold: S.bold },
];

export const BUCKET = Object.fromEntries(BUCKETS.map((b) => [b.key, b]));

const TONE_GLYPH = { you: "◆", broken: "✗", ready: "✓", busy: "◐", waiting: "◌", idle: "·", done: "✓", review: "◉" };

function layoutEpic(epic, W, top, height) {
  const kids = epic.children;
  const byKey = new Map(kids.map((c) => [c.key, c]));
  const blocks = new Map(kids.map((c) => [c.key, []]));
  for (const c of kids) for (const b of c.blockedBy) blocks.get(b)?.push(c.key);
  const isLinked = (c) => c.blockedBy.length > 0 || blocks.get(c.key).length > 0;
  const linked = kids.filter(isLinked);
  const loose = kids.filter((c) => !isLinked(c));

  const layer = new Map();
  const depth = (k, seen = new Set()) => {
    if (layer.has(k)) return layer.get(k);
    if (seen.has(k)) return 0;
    seen.add(k);
    const d = Math.max(-1, ...byKey.get(k).blockedBy.map((b) => depth(b, seen))) + 1;
    layer.set(k, d);
    return d;
  };
  for (const c of linked) depth(c.key);
  const L = linked.length ? Math.max(...layer.values()) + 1 : 0;
  const cols = Array.from({ length: L }, () => []);
  for (const c of linked) cols[layer.get(c.key)].push(c.key);
  const pos = new Map();
  const index = () => cols.forEach((col) => col.forEach((k, i) => pos.set(k, i)));
  index();
  const mean = (ks) => (ks.length ? ks.reduce((n, k) => n + pos.get(k), 0) / ks.length : null);
  for (let sweep = 0; sweep < 4; sweep++) {
    const order = sweep % 2 ? [...cols.keys()].reverse() : [...cols.keys()];
    for (const li of order) {
      const bary = (k) => mean(sweep % 2 ? blocks.get(k) : byKey.get(k).blockedBy) ?? pos.get(k);
      cols[li].sort((a, b) => bary(a) - bary(b));
      index();
    }
  }

  const nodes = [];
  const edges = [];
  let gapX = 7;
  let nw = L ? Math.floor((W - 4 - (L - 1) * gapX) / L) : 0;
  if (nw > 32) nw = 32;
  if (L && nw < 18) {
    gapX = 4;
    nw = Math.max(12, Math.floor((W - 4 - (L - 1) * gapX) / L));
  }
  const nh = 4;
  const rowsMax = Math.max(0, ...cols.map((c) => c.length));
  const looseH = loose.length ? 2 + 3 * Math.ceil(loose.length / Math.max(1, Math.floor((W - 2) / 28))) : 0;
  const gapY = rowsMax * (nh + 1) - 1 + looseH + 1 <= height ? 1 : 0;
  const graphW = L * nw + (L - 1) * gapX;
  const graphH = rowsMax ? rowsMax * nh + (rowsMax - 1) * gapY : 0;
  const gx = Math.max(1, Math.floor((W - graphW) / 2));
  const gy = top;
  cols.forEach((col, li) => {
    const colH = col.length * nh + (col.length - 1) * gapY;
    const y0 = gy + Math.floor((graphH - colH) / 2);
    col.forEach((k, i) => nodes.push({ key: k, c: byKey.get(k), x: gx + li * (nw + gapX), y: y0 + i * (nh + gapY), w: nw, h: nh }));
  });
  const at = new Map(nodes.map((n) => [n.key, n]));
  for (const c of linked) for (const b of c.blockedBy) if (at.has(b)) edges.push([b, c.key]);

  let looseTop = null;
  if (loose.length) {
    looseTop = gy + graphH + (graphH ? 1 : 0);
    const perRow = Math.max(1, Math.min(loose.length, Math.floor((W - 2) / 28)));
    const lw = Math.min(40, Math.floor((W - 2 - (perRow - 1) * 2) / perRow));
    const lx = Math.max(1, Math.floor((W - (perRow * lw + (perRow - 1) * 2)) / 2));
    loose.forEach((c, i) => {
      nodes.push({ key: c.key, c, x: lx + (i % perRow) * (lw + 2), y: looseTop + 1 + Math.floor(i / perRow) * 3, w: lw, h: 3, compact: true });
    });
  }
  return { nodes, edges, graph: { x: gx, y: gy, w: graphW, h: graphH }, looseTop, blocks };
}

function makeGrid(w, h) {
  const cells = Array.from({ length: h }, () => Array.from({ length: w }, () => [" ", null]));
  return {
    put(x, y, segs, maxW = w - x) {
      if (y < 0 || y >= h) return;
      let cx = x;
      for (const [text, style] of segs) {
        for (const ch of String(text).replace(/[\r\n\t]+/g, " ")) {
          if (cx >= x + maxW || cx >= w) return;
          if (cx >= 0) cells[y][cx] = [ch, style];
          cx++;
        }
      }
    },
    lines() {
      return cells.map((row) => {
        let out = "";
        let run = "";
        let style = null;
        for (const [ch, st] of row) {
          if (st !== style) {
            out += style ? style(run) : run;
            run = "";
            style = st;
          }
          run += ch;
        }
        return out + (style ? style(run) : run);
      });
    },
  };
}

export function progressRow(view, epic, W, y, images, index) {
  const { gfx, withAlpha, bucketColor } = view;
  const total = epic.children.length;
  const counts = Object.fromEntries(BUCKETS.map((b) => [b.key, epic.children.filter((c) => c.bucket === b.key).length]));
  const inner = W - 4;
  const labelW = Math.min(46, Math.floor(inner * 0.34));
  const barW = Math.max(16, Math.min(56, Math.floor(inner * 0.3)));
  const legend = [[`${counts.done}/${total} done`, S.bGreen]];
  for (const b of BUCKETS.slice(1)) if (counts[b.key]) legend.push(["   ● ", b.style], [`${counts[b.key]} ${b.label}`, S.muted]);
  let bar;
  if (gfx.on) {
    bar = [[" ".repeat(barW), null]];
    const segs = BUCKETS.filter((b) => counts[b.key]).map((b) => ({ bucket: b.key, n: counts[b.key] }));
    images.push({
      id: 100 + index,
      col: 2 + labelW + 2,
      row: y,
      cols: barW,
      rows: 1,
      z: -1,
      sig: `${gfx.sig}:${y},${2 + labelW + 2},${barW}:${JSON.stringify(segs)}`,
      paint: () => {
        const cv = new Canvas(barW * gfx.cw, gfx.ch);
        const h = Math.max(6, Math.round(gfx.ch * 0.36));
        const top = (cv.h - h) / 2;
        const r = h / 2;
        const gap = Math.max(2, Math.round(gfx.cw * 0.18));
        const usable = cv.w - gap * (segs.length - 1);
        let x = 0;
        segs.forEach((s, i) => {
          const w = i === segs.length - 1 ? cv.w - x : Math.max(h, Math.round((usable * s.n) / total));
          const c = s.bucket === "todo" ? withAlpha(gfx.colors.fg, 0.28) : bucketColor(s.bucket);
          cv.roundRect(x, top, w, h, r, { fill: c });
          x += w + gap;
        });
        return cv;
      },
    });
  } else {
    let used = 0;
    bar = BUCKETS.filter((b) => counts[b.key]).map((b, i, arr) => {
      const n = i === arr.length - 1 ? barW - used : Math.max(1, Math.round((barW * counts[b.key]) / total));
      used += n;
      return ["━".repeat(Math.max(0, n)), b.style];
    });
  }
  return frameRaw(
    BOXES.round,
    S.muted,
    fit([[epic.key, S.bold], ["  ", null], [epic.summary, S.muted]], labelW) + "  " + fit(bar, barW) + "  " + fit(legend, inner - labelW - barW - 4),
  );
}

export function graphView(view, W, top, height, images) {
  const { state, gfx, epics, currentEpic, ticketByKey, withAlpha, bucketColor } = view;
  const epic = currentEpic();
  const grid = makeGrid(W, height);
  if (!epic) {
    grid.put(2, 1, [["No epic with child tickets among the active tickets.", S.muted]]);
    return grid.lines();
  }
  const many = epics().length > 1;
  const title = [["Dependencies  ", S.bold], [epic.key, S.bold], ["  ", null], [epic.summary, S.muted]];
  grid.put(1, 0, title, W - (many ? 22 : 2));
  if (many) grid.put(W - 20, 0, [["e", S.bold], [` next epic (${epics().indexOf(epic) + 1}/${epics().length})`, S.muted]]);
  const lay = layoutEpic(epic, W, 2, height - 2);
  const cut = lay.nodes.filter((n) => n.y + n.h > height);
  lay.nodes = lay.nodes.filter((n) => n.y + n.h <= height);
  lay.edges = lay.edges.filter((e) => e.every((k) => lay.nodes.some((n) => n.key === k)));
  lay.graph.h = Math.min(lay.graph.h, height - lay.graph.y);
  if (cut.length) grid.put(1, height - 1, [[`↓ ${cut.length} more; make the pane taller to see ${cut.map((n) => n.key).join(", ")}`, S.muted]]);
  if (!lay.nodes.some((n) => n.key === state.nodeKey)) state.nodeKey = lay.nodes[0]?.key ?? null;
  const sel = lay.nodes.find((n) => n.key === state.nodeKey);
  state.graph = lay;
  if (lay.looseTop != null && lay.looseTop < height - 1) grid.put(1, lay.looseTop, [["Not linked to other tickets", S.muted]]);

  if (gfx.on && lay.edges.length) {
    const { x: gx, y: gy, w: gw, h: gh } = lay.graph;
    const at = new Map(lay.nodes.map((n) => [n.key, n]));
    const pathSig = lay.edges.map((e) => e.join(">")).join(",");
    images.push({
      id: 200,
      col: gx,
      row: top + gy,
      cols: gw,
      rows: gh,
      z: -2,
      sig: `${gfx.sig}:${top}:${gx},${gy},${gw},${gh}:${pathSig}:${state.nodeKey}:${lay.nodes.map((n) => `${n.x},${n.y}`).join(";")}`,
      paint: () => {
        const cv = new Canvas(gw * gfx.cw, gh * gfx.ch);
        const ordered = [...lay.edges].sort((a, b) => a.includes(state.nodeKey) - b.includes(state.nodeKey));
        for (const [from, to] of ordered) {
          const a = at.get(from);
          const b = at.get(to);
          const hot = from === state.nodeKey || to === state.nodeKey;
          const ax = (a.x + a.w - gx) * gfx.cw - gfx.cw * 0.35;
          const ay = (a.y - gy + a.h / 2) * gfx.ch;
          const bx = (b.x - gx) * gfx.cw + gfx.cw * 0.3;
          const by = (b.y - gy + b.h / 2) * gfx.ch;
          const al = gfx.cw * 0.95;
          const aw = gfx.ch * 0.15;
          const ex = bx - al * 0.8;
          const dx = Math.max(gfx.cw * 2, (ex - ax) * 0.5);
          const pts = [];
          for (let i = 0; i <= 32; i++) {
            const t = i / 32;
            const u = 1 - t;
            pts.push([
              u * u * u * ax + 3 * u * u * t * (ax + dx) + 3 * u * t * t * (ex - dx) + t * t * t * ex,
              u * u * u * ay + 3 * u * u * t * ay + 3 * u * t * t * by + t * t * t * by,
            ]);
          }
          const c = hot ? bucketColor(at.get(state.nodeKey).c.bucket) : withAlpha(gfx.colors.fg, 0.38);
          const width = hot ? Math.max(2.5, gfx.cw * 0.24) : Math.max(1.5, gfx.cw * 0.13);
          cv.polyline(pts, width, c);
          cv.triangle([[bx, by], [bx - al, by - aw], [bx - al, by + aw]], c);
        }
        return cv;
      },
    });
  }

  const blockersOf = (n) => n.c.blockedBy;
  for (const n of lay.nodes) {
    const b = BUCKET[n.c.bucket];
    const isSel = n.key === state.nodeKey;
    const related = sel && (sel.c.blockedBy.includes(n.key) || n.c.blockedBy.includes(sel.key));
    const t = ticketByKey(n.key);
    const mark = t ? [[` ${TONE_GLYPH[t.tone] ?? "·"}`, TONE_STYLE[t.tone][1]]] : [];
    const innerW = n.w - 4;
    if (gfx.on) {
      images.push({
        id: 300 + lay.nodes.indexOf(n),
        col: n.x,
        row: top + n.y,
        cols: n.w,
        rows: n.h,
        z: -1,
        sig: `${gfx.sig}:${top}:${n.key}:${n.x},${n.y},${n.w},${n.h}:${n.c.bucket}:${isSel}:${related}`,
        paint: () => {
          const cv = new Canvas(n.w * gfx.cw, n.h * gfx.ch);
          const c = bucketColor(n.c.bucket);
          const ix = gfx.cw * 0.4;
          const iy = gfx.ch * 0.22;
          cv.roundRect(ix, iy, cv.w - ix * 2, cv.h - iy * 2, gfx.ch * 0.38, {
            fill: withAlpha(c, isSel ? 0.26 : n.c.bucket === "todo" ? 0.06 : 0.13),
            stroke: withAlpha(c, isSel ? 1 : related ? 0.85 : n.c.bucket === "todo" ? 0.35 : 0.6),
            width: isSel ? Math.max(3, gfx.cw * 0.24) : Math.max(1.5, gfx.cw * 0.12),
          });
          return cv;
        },
      });
    } else {
      const box = isSel ? BOXES.heavy : BOXES.round;
      const st = isSel ? b.bold : b.style;
      grid.put(n.x, n.y, [[box.tl + box.h.repeat(n.w - 2) + box.tr, st]]);
      for (let r = 1; r < n.h - 1; r++) {
        grid.put(n.x, n.y + r, [[box.v, st]]);
        grid.put(n.x + n.w - 1, n.y + r, [[box.v, st]]);
      }
      grid.put(n.x, n.y + n.h - 1, [[box.bl + box.h.repeat(n.w - 2) + box.br, st]]);
    }
    if (n.compact) {
      grid.put(n.x + 2, n.y + 1, [[n.key, b.bold], ...mark, ["  ", null], [n.c.summary, S.text]], innerW);
    } else {
      const status = gfx.on || !blockersOf(n).length ? n.c.status : `${n.c.status} ⇠ ${blockersOf(n).join(", ")}`;
      const head = [[n.key, b.bold], ...mark];
      const headW = head.reduce((w, [t]) => w + len(t), 0);
      const statusW = Math.min(len(status), innerW - headW - 2);
      grid.put(n.x + 2, n.y + 1, head, innerW);
      if (statusW > 3) grid.put(n.x + 2 + innerW - statusW, n.y + 1, [[status, S.muted]], statusW);
      grid.put(n.x + 2, n.y + 2, [[n.c.summary, isSel ? S.bold : S.text]], innerW);
    }
    state.hits.push({ key: n.key, x0: n.x, x1: n.x + n.w - 1, y0: top + n.y, y1: top + n.y + n.h - 1 });
  }
  return grid.lines();
}
