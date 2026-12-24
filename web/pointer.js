"use strict";

// Work in normalized video coordinates so a saved alignment survives window,
// fullscreen, quality and device pixel ratio changes.
function videoPoint(video, e) {
  const r = video.getBoundingClientRect();
  const vw = video.videoWidth || r.width,
    vh = video.videoHeight || r.height;
  const scale = Math.min(r.width / vw, r.height / vh);
  const width = vw * scale,
    height = vh * scale;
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
    const pixel = 1 / (size * (hi - lo));
    if (pos <= pixel) return 0;
    if (pos >= 1 - pixel) return 1;
    return pos;
  }
  return {
    x: axis(point.x, point.width, calibration?.x),
    y: axis(point.y, point.height, calibration?.y),
  };
}

const alignmentTargets = [0.1, 0.9];
function fitPointer(first, last) {
  const result = {};
  for (const key of ["x", "y"]) {
    const span = (last[key] - first[key]) / (alignmentTargets[1] - alignmentTargets[0]);
    const center = (first[key] + last[key]) / 2;
    const size = key === "x" ? last.width : last.height;
    // Discard subpixel click noise and keep an already aligned center stationary.
    const mid = Math.abs(center - 0.5) * size <= 1 ? 0.5 : center;
    const half = Math.abs(span - 1) * size <= 2 ? 0.5 : span / 2;
    result[key] = [mid - half, mid + half];
  }
  return validPointer(result) ? result : null;
}

function validPointer(value) {
  return ["x", "y"].every((key) => {
    const pair = value?.[key];
    return (
      Array.isArray(pair) &&
      pair.length === 2 &&
      pair.every(Number.isFinite) &&
      pair[0] >= -0.05 &&
      pair[0] <= 0.2 &&
      pair[1] >= 0.8 &&
      pair[1] <= 1.05 &&
      Math.abs(pair[0] + pair[1] - 1) < 0.08
    );
  });
}
