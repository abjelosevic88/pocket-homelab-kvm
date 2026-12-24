"use strict";

// Work in normalized video coordinates so a saved alignment survives window,
// fullscreen, quality and device pixel ratio changes.
function videoPoint(video, e) {
  const r = video.getBoundingClientRect();
  const vw = video.videoWidth || r.width,
    vh = video.videoHeight || r.height;
  const scale = Math.min(r.width / vw, r.height / vh);
  // The bounding rect already includes the zoom that hides encoded margins.
  const fill = video.classList.contains("fill");
  const width = fill ? r.width : vw * scale,
    height = fill ? r.height : vh * scale;
  return {
    x: 0.5 + (e.clientX - r.left - r.width / 2) / width,
    y: 0.5 + (e.clientY - r.top - r.height / 2) / height,
    width,
    height,
  };
}

function mapPointer(point, calibration) {
  function axis(value, size, bounds) {
    const [lo, hi] = bounds || [0, 1];
    const pos = (value - lo) / (hi - lo);
    // The right/bottom bounding edges are exclusive. Snap the last reachable
    // CSS pixel on both sides to the HID endpoint, keeping the center fixed.
    // Allow for subpixel rounding in the browser's transformed rectangle.
    const pixel = 1.001 / (size * (hi - lo));
    if (pos <= pixel) return 0;
    if (pos >= 1 - pixel) return 1;
    return pos;
  }
  return {
    x: axis(point.x, point.width, calibration?.x),
    y: axis(point.y, point.height, calibration?.y),
  };
}

// Browser letterboxing is already handled above. A mirrored display can also
// include a second, baked-in border inside the encoded picture. Probe 48
// scanlines per axis and require matching dark strips at opposite edges.
function pictureInset(pixels, length, vertical) {
  function lit(i) {
    let count = 0;
    for (let j = 0; j < 48; j++) {
      const offset = 4 * (vertical ? i * 48 + j : j * length + i);
      // Chroma subsampling can bleed a bright color into a black edge.
      // Use brightness instead of the brightest channel.
      if (pixels[offset] + 2 * pixels[offset + 1] + pixels[offset + 2] > 64) count++;
    }
    return count;
  }
  function edge(start, step) {
    for (let i = 0; i <= length * 0.18; i++) {
      const n = lit(start + step * i);
      if (n <= 3) continue;
      if (n < 6 || lit(start + step * (i + 2)) < 6) return null;
      return i;
    }
    return null;
  }
  const a = edge(0, 1),
    b = edge(length - 1, -1);
  if (a === null || b === null || Math.abs(a - b) > 2) return null;
  return Math.round((a + b) / 2);
}

// The old cursor disappears after the user moves. A small isolated difference
// lets us measure its position without knowing its shape or its exact hotspot.
function cursorChange(old, background) {
  const side = 96;
  let left = side,
    top = side,
    right = 0,
    bottom = 0,
    count = 0;
  for (let i = 0; i < side * side; i++) {
    const p = i * 4;
    const diff =
      Math.abs(old.data[p] - background[p]) +
      Math.abs(old.data[p + 1] - background[p + 1]) +
      Math.abs(old.data[p + 2] - background[p + 2]);
    if (diff < 165) continue;
    const x = i % side,
      y = Math.floor(i / side);
    left = Math.min(left, x);
    right = Math.max(right, x);
    top = Math.min(top, y);
    bottom = Math.max(bottom, y);
    if (++count > 1100) return null;
  }
  const w = right - left + 1,
    h = bottom - top + 1;
  if (
    count < 16 ||
    left < 1 ||
    top < 1 ||
    right >= side - 1 ||
    bottom >= side - 1 ||
    w < 4 ||
    h < 5 ||
    w > 42 ||
    h > 50 ||
    count > w * h * 0.93
  )
    return null;
  return { sent: old.sent, x: old.left + left, y: old.top + top, w, h };
}

// Fit only scale about the center. Pairwise distances cancel the hotspot offset.
// Require agreement between different locations on opposite sides of the screen.
function estimateInset(points, axis, length, baseline) {
  const estimates = [];
  const used = new Set();
  for (let i = 0; i < points.length; i++) {
    const a = points[i];
    for (const b of points.slice(0, i)) {
      const distance = a.sent[axis] - b.sent[axis];
      if (Math.abs(distance) < 0.45 || Math.abs(a.w - b.w) > 2 || Math.abs(a.h - b.h) > 2) continue;
      const inset = (length - (a[axis] - b[axis]) / distance) / 2;
      if (Math.abs(inset - baseline) > length * 0.015) continue;
      estimates.push(inset);
      used.add(a);
      used.add(b);
    }
  }
  if (estimates.length < 4 || used.size < 4) return null;
  estimates.sort((a, b) => a - b);
  const middle = estimates[Math.floor(estimates.length / 2)];
  if (estimates.filter((v) => Math.abs(v - middle) <= 1.5).length < 0.75 * estimates.length) return null;
  return Math.abs(middle - baseline) < 1.25 ? baseline : Math.round(middle);
}

class AutoPointer {
  constructor() {
    this.bounds = {};
    this.edges = {};
    this.points = [];
    this.nextProbe = 0;
    this.samples = 0;
  }
  resetMotion() {
    this.pending = this.patch = null;
    this.held = false;
  }
  observe(message, now, delay) {
    if (message.t !== "ma" || message.b || message.w) {
      this.resetMotion();
      this.held = !!message.b;
      return;
    }
    this.held = false;
    this.pending = { sent: message, due: now + delay };
  }
  updateAxis(key, length, margin) {
    const edge = (this.edges[key] ??= { recent: [] });
    if (margin === null) {
      edge.recent.length = 0;
      return;
    }
    edge.recent.push(margin);
    if (edge.recent.length > 3) edge.recent.shift();
    if (edge.recent.length < 3) return;
    const [min, median, max] = [...edge.recent].sort((a, b) => a - b);
    if (max - min > 1 || (edge.base !== undefined && Math.abs(edge.base - median) <= 1)) return;
    edge.base = median;
    this.points = [];
    this.patch = null;
    this.bounds[key] = [median / length, 1 - median / length];
  }
  frame(video, now) {
    if (this.disabled || this.held || !video.videoWidth || video.readyState < 2) return;
    const width = video.videoWidth,
      height = video.videoHeight;
    if (width !== this.width || height !== this.height) {
      this.width = width;
      this.height = height;
      this.bounds = {};
      this.edges = {};
      this.points = [];
      this.patch = null;
      this.nextProbe = now + 150;
      this.samples = 0;
    }
    if (now < this.nextProbe && (!this.pending || now < this.pending.due)) return;
    try {
      if (!this.ctx) {
        this.ctx = document.createElement("canvas").getContext("2d", { willReadFrequently: true });
        this.ctx.canvas.width = Math.max(width, 96);
        this.ctx.canvas.height = Math.max(height, 96);
        this.ctx.imageSmoothingEnabled = false;
      }
      const ctx = this.ctx;
      if (now >= this.nextProbe) {
        if (ctx.canvas.width < width || ctx.canvas.height < height) {
          ctx.canvas.width = width;
          ctx.canvas.height = height;
          ctx.imageSmoothingEnabled = false;
        }
        ctx.drawImage(video, 0, 0, width, 48);
        this.updateAxis("x", width, pictureInset(ctx.getImageData(0, 0, width, 48).data, width, false));
        ctx.drawImage(video, 0, 0, 48, height);
        this.updateAxis(
          "y",
          height,
          pictureInset(ctx.getImageData(0, 0, 48, height).data, height, true),
        );
        this.nextProbe = now + (++this.samples < 6 ? 230 : 4000);
      }
      if (!this.pending || now < this.pending.due) return;
      const { sent } = this.pending;
      this.pending = null;
      const read = (x, y) => {
        ctx.drawImage(video, x, y, 96, 96, 0, 0, 96, 96);
        return ctx.getImageData(0, 0, 96, 96).data;
      };
      const old = this.patch;
      this.patch = null;
      if (old && Math.hypot((sent.x - old.sent.x) * width, (sent.y - old.sent.y) * height) > 110) {
        const sample = cursorChange(old, read(old.left, old.top));
        if (sample) {
          this.points.push(sample);
          if (this.points.length > 16) this.points.shift();
          for (const [key, length] of [
            ["x", width],
            ["y", height],
          ]) {
            const margin = estimateInset(this.points, key, length, this.edges[key]?.base ?? 0);
            if (margin !== null) this.bounds[key] = [margin / length, 1 - margin / length];
          }
        }
      }
      const origin = (key, length) => {
        const margin = this.bounds[key]?.[0] ?? 0;
        return Math.round(length * (margin + sent[key] * (1 - 2 * margin))) - 40;
      };
      const left = origin("x", width),
        top = origin("y", height);
      if (left >= 0 && top >= 0 && left + 96 <= width && top + 96 <= height)
        this.patch = { left, top, sent, data: read(left, top) };
    } catch {
      // Browsers that disallow canvas readback can still use the raw mapping.
      this.disabled = true;
      this.ctx = null;
      this.bounds = {};
      this.resetMotion();
    }
  }
}
