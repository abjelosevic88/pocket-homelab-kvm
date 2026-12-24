"use strict";
// Pocket KVM web client: pulls H.264 over WebRTC and forwards keyboard/mouse
// over a WebSocket. Access key is held in a cookie set by the server.

const $ = (id) => document.getElementById(id);
const screen = $("screen"), dot = $("dot"), statusEl = $("status");
let pc = null, ws = null, mouseMode = "abs";

function setStatus(s, cls) { statusEl.textContent = s; dot.className = "dot " + (cls || ""); }

// ---- input channel ----------------------------------------------------------
function openInput() {
  const proto = location.protocol === "https:" ? "wss" : "ws";
  ws = new WebSocket(`${proto}://${location.host}/ws/input`);
  ws.onclose = () => { ws = null; };
}
function send(obj) { if (ws && ws.readyState === 1) ws.send(JSON.stringify(obj)); }

// ---- WebRTC video -----------------------------------------------------------
async function connect() {
  $("idle").classList.add("hidden");
  setStatus("connecting", "wait");
  openInput();

  pc = new RTCPeerConnection({ iceServers: window.__ICE__ || [] });
  pc.addTransceiver("video", { direction: "recvonly" });
  pc.ontrack = (e) => { screen.srcObject = e.streams[0]; };
  pc.onconnectionstatechange = () => {
    const s = pc.connectionState;
    if (s === "connected") setStatus("live", "ok");
    else if (s === "failed" || s === "disconnected") setStatus(s, "bad");
    else if (s === "closed") setStatus("idle", "");
  };

  const offer = await pc.createOffer();
  await pc.setLocalDescription(offer);
  try {
    const r = await fetch("api/offer", {
      method: "POST", headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ type: offer.type, sdp: offer.sdp }),
    });
    if (!r.ok) throw new Error(await r.text());
    const answer = await r.json();
    await pc.setRemoteDescription(answer);
  } catch (err) {
    setStatus("error", "bad");
    console.error(err);
  }
}

// ---- keyboard ---------------------------------------------------------------
const passthrough = new Set(["F5", "F11", "F12"]); // let a few browser keys through unless locked
let kbLocked = false;

function onKey(down) {
  return (e) => {
    // Always forward; prevent the browser from acting on it when we can.
    if (kbLocked || !passthrough.has(e.code)) e.preventDefault();
    send({ t: "k", a: down ? "d" : "u", c: e.code });
  };
}
window.addEventListener("keydown", onKey(true));
window.addEventListener("keyup", onKey(false));
// Release everything if we lose focus, so nothing sticks on the target.
window.addEventListener("blur", () => send({ t: "kr" }));
document.addEventListener("visibilitychange", () => { if (document.hidden) send({ t: "kr" }); });

// ---- mouse ------------------------------------------------------------------
function absFromEvent(e) {
  // Map client coords to 0..1 of the actual video content (object-fit: contain).
  const r = screen.getBoundingClientRect();
  const vw = screen.videoWidth || r.width, vh = screen.videoHeight || r.height;
  const scale = Math.min(r.width / vw, r.height / vh);
  const dw = vw * scale, dh = vh * scale;
  const ox = r.left + (r.width - dw) / 2, oy = r.top + (r.height - dh) / 2;
  let x = (e.clientX - ox) / dw, y = (e.clientY - oy) / dh;
  x = Math.max(0, Math.min(1, x)); y = Math.max(0, Math.min(1, y));
  return { x, y };
}

screen.addEventListener("mousemove", (e) => {
  if (mouseMode === "off") return;
  if (mouseMode === "rel" && document.pointerLockElement === screen) {
    send({ t: "mr", dx: e.movementX, dy: e.movementY, b: e.buttons });
  } else if (mouseMode === "abs") {
    const p = absFromEvent(e);
    send({ t: "ma", x: p.x, y: p.y, b: e.buttons });
  }
});
screen.addEventListener("mousedown", (e) => {
  e.preventDefault();
  if (mouseMode === "rel" && document.pointerLockElement !== screen) { screen.requestPointerLock(); return; }
  if (mouseMode === "abs") { const p = absFromEvent(e); send({ t: "ma", x: p.x, y: p.y, b: e.buttons }); }
  else if (mouseMode === "rel") send({ t: "mr", dx: 0, dy: 0, b: e.buttons });
});
screen.addEventListener("mouseup", (e) => {
  e.preventDefault();
  if (mouseMode === "abs") { const p = absFromEvent(e); send({ t: "ma", x: p.x, y: p.y, b: e.buttons }); }
  else send({ t: "mr", dx: 0, dy: 0, b: e.buttons });
});
screen.addEventListener("contextmenu", (e) => e.preventDefault());
screen.addEventListener("wheel", (e) => {
  e.preventDefault();
  const w = e.deltaY > 0 ? -1 : 1;
  if (mouseMode === "abs") { const p = absFromEvent(e); send({ t: "ma", x: p.x, y: p.y, b: e.buttons, w }); }
  else if (mouseMode === "rel") send({ t: "mr", dx: 0, dy: 0, b: e.buttons, w });
}, { passive: false });

// ---- controls ---------------------------------------------------------------
$("connect").addEventListener("click", connect);
$("mousemode").addEventListener("change", (e) => {
  mouseMode = e.target.value;
  if (mouseMode !== "rel" && document.pointerLockElement) document.exitPointerLock();
});
$("ctrlaltdel").addEventListener("click", () => {
  for (const c of ["ControlLeft", "AltLeft", "Delete"]) send({ t: "k", a: "d", c });
  setTimeout(() => send({ t: "kr" }), 100);
});
$("full").addEventListener("click", async () => {
  if (!document.fullscreenElement) {
    await document.documentElement.requestFullscreen();
    if (navigator.keyboard && navigator.keyboard.lock) {
      try { await navigator.keyboard.lock(); kbLocked = true; } catch (_) {}
    }
  } else {
    document.exitFullscreen();
  }
});
$("kbd").addEventListener("click", async () => {
  if (!document.fullscreenElement) await document.documentElement.requestFullscreen();
  if (navigator.keyboard && navigator.keyboard.lock) {
    try { await navigator.keyboard.lock(); kbLocked = true; $("kbd").classList.add("on"); } catch (_) {}
  }
});
document.addEventListener("fullscreenchange", () => {
  if (!document.fullscreenElement) { kbLocked = false; if (navigator.keyboard && navigator.keyboard.unlock) navigator.keyboard.unlock(); }
});

// Reveal the top bar when the pointer is near the top or on tap.
let barTimer;
function flashBar() {
  const bar = $("bar"); bar.classList.add("show");
  clearTimeout(barTimer); barTimer = setTimeout(() => bar.classList.remove("show"), 2500);
}
window.addEventListener("mousemove", (e) => { if (e.clientY < 60) flashBar(); });
window.addEventListener("touchstart", flashBar, { passive: true });

// Register the service worker for installability (PWA).
if ("serviceWorker" in navigator) navigator.serviceWorker.register("sw.js").catch(() => {});
