import { deflateSync } from "node:zlib";

const clamp01 = (v) => (v < 0 ? 0 : v > 1 ? 1 : v);

export class Canvas {
  constructor(w, h) {
    this.w = Math.max(1, Math.round(w));
    this.h = Math.max(1, Math.round(h));
    this.px = new Uint8ClampedArray(this.w * this.h * 4);
  }
  plot(x, y, c, a) {
    a *= c[3] ?? 1;
    if (a <= 0.004 || x < 0 || y < 0 || x >= this.w || y >= this.h) return;
    const i = (y * this.w + x) * 4;
    const p = this.px;
    const da = p[i + 3] / 255;
    const oa = a + da * (1 - a);
    for (let k = 0; k < 3; k++) p[i + k] = (c[k] * a + p[i + k] * da * (1 - a)) / oa;
    p[i + 3] = oa * 255;
  }
  each(x0, y0, x1, y1, fn) {
    for (let y = Math.max(0, Math.floor(y0)); y < Math.min(this.h, Math.ceil(y1)); y++)
      for (let x = Math.max(0, Math.floor(x0)); x < Math.min(this.w, Math.ceil(x1)); x++) fn(x, y, x + 0.5, y + 0.5);
  }
  roundRect(x, y, w, h, r, { fill, stroke, width = 1 } = {}) {
    const cx = x + w / 2;
    const cy = y + h / 2;
    this.each(x - 1, y - 1, x + w + 1, y + h + 1, (px, py, fx, fy) => {
      const qx = Math.abs(fx - cx) - w / 2 + r;
      const qy = Math.abs(fy - cy) - h / 2 + r;
      const d = Math.hypot(Math.max(qx, 0), Math.max(qy, 0)) + Math.min(Math.max(qx, qy), 0) - r;
      if (fill) this.plot(px, py, fill, clamp01(0.5 - d));
      if (stroke) this.plot(px, py, stroke, clamp01(width / 2 + 0.5 - Math.abs(d + width / 2)));
    });
  }
  polyline(points, width, color) {
    const xs = points.map((p) => p[0]);
    const ys = points.map((p) => p[1]);
    const pad = width + 2;
    const bx = Math.max(0, Math.floor(Math.min(...xs) - pad));
    const by = Math.max(0, Math.floor(Math.min(...ys) - pad));
    const bw = Math.min(this.w, Math.ceil(Math.max(...xs) + pad)) - bx;
    const bh = Math.min(this.h, Math.ceil(Math.max(...ys) + pad)) - by;
    if (bw <= 0 || bh <= 0) return;
    const mask = new Float32Array(bw * bh);
    for (let s = 1; s < points.length; s++) {
      const [ax, ay] = points[s - 1];
      const [qx, qy] = points[s];
      const dx = qx - ax;
      const dy = qy - ay;
      const l2 = dx * dx + dy * dy || 1;
      this.each(Math.min(ax, qx) - pad, Math.min(ay, qy) - pad, Math.max(ax, qx) + pad, Math.max(ay, qy) + pad, (px, py, fx, fy) => {
        const t = clamp01(((fx - ax) * dx + (fy - ay) * dy) / l2);
        const d = Math.hypot(fx - ax - t * dx, fy - ay - t * dy);
        const i = (py - by) * bw + (px - bx);
        if (i >= 0 && i < mask.length) mask[i] = Math.max(mask[i], clamp01(width / 2 + 0.5 - d));
      });
    }
    for (let y = 0; y < bh; y++) for (let x = 0; x < bw; x++) if (mask[y * bw + x]) this.plot(bx + x, by + y, color, mask[y * bw + x]);
  }
  triangle(pts, color) {
    const area = (pts[1][0] - pts[0][0]) * (pts[2][1] - pts[0][1]) - (pts[2][0] - pts[0][0]) * (pts[1][1] - pts[0][1]);
    const sign = area < 0 ? -1 : 1;
    const xs = pts.map((p) => p[0]);
    const ys = pts.map((p) => p[1]);
    this.each(Math.min(...xs) - 1, Math.min(...ys) - 1, Math.max(...xs) + 1, Math.max(...ys) + 1, (px, py, fx, fy) => {
      let d = Infinity;
      for (let k = 0; k < 3; k++) {
        const [ax, ay] = pts[k];
        const [bx, by] = pts[(k + 1) % 3];
        const ex = bx - ax;
        const ey = by - ay;
        d = Math.min(d, (sign * (ex * (fy - ay) - ey * (fx - ax))) / (Math.hypot(ex, ey) || 1));
      }
      this.plot(px, py, color, clamp01(d + 0.5));
    });
  }
}

export const kittyImage = (id, col, row, cols, rows, z, canvas) => {
  const data = deflateSync(Buffer.from(canvas.px.buffer)).toString("base64");
  let seq = `\x1b[${row + 1};${col + 1}H`;
  for (let i = 0; i < data.length || i === 0; i += 4096) {
    const more = i + 4096 < data.length ? 1 : 0;
    const ctl = i === 0 ? `a=T,f=32,o=z,s=${canvas.w},v=${canvas.h},i=${id},c=${cols},r=${rows},C=1,z=${z},q=2,` : "";
    seq += `\x1b_G${ctl}m=${more};${data.slice(i, i + 4096)}\x1b\\`;
  }
  return seq;
};

export const kittyDelete = (id) => `\x1b_Ga=d,d=I,i=${id},q=2\x1b\\`;
