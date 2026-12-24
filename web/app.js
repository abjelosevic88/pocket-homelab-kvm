"use strict";
const $ = (id) => document.getElementById(id);
const screen = $("screen"),
  bar = $("bar");
const profiles = ["low", "remote", "balanced", "detail"];
let active,
  cfg,
  retryTimer,
  failures = 0,
  fallback = false,
  level = 2;
let viewer,
  lastChange,
  upgradeAfter,
  mouseMode = "abs",
  kbLocked = false;
let motion, motionFrame;

const view = $("view");
const quality = $("quality");
let preferredView,
  hideCursor = true;
try {
  preferredView = localStorage.getItem("kvm.view");
  const saved = localStorage.getItem("kvm.quality");
  if (profiles.includes(saved)) quality.value = saved;
  if (localStorage.getItem("kvm.hideCursor") === "0") hideCursor = false;
} catch {}

function updateCursor() {
  const hide =
    hideCursor &&
    !!active?.pong &&
    !active.waiting &&
    mouseMode !== "off" &&
    !bar.classList.contains("show");
  screen.classList.toggle("nocursor", hide);
  $("hideCursor").classList.toggle("on", hideCursor);
}
$("hideCursor").onclick = () => {
  hideCursor = !hideCursor;
  try {
    localStorage.setItem("kvm.hideCursor", hideCursor ? "1" : "0");
  } catch {}
  updateCursor();
  $("hideCursor").blur();
};

function sizeDesktop() {
  const mode = preferredView || (innerWidth >= innerHeight ? "fill" : "fit");
  if (view.value !== mode) view.value = mode;
  screen.classList.toggle("fill", mode === "fill");
  const w = screen.videoWidth,
    h = screen.videoHeight;
  const tracker = active?.pointer;
  if (mode === "original" || !w || !h || tracker?.width !== w || tracker.height !== h || tracker.disabled) {
    screen.style.transform = "";
    return;
  }
  // Trim only stable, symmetric video margins. Never zoom from cursor estimates.
  const x = tracker.edges.x?.base || 0,
    y = tracker.edges.y?.base || 0;
  const width = w - 2 * x,
    height = h - 2 * y;
  if (mode === "fill") {
    screen.style.transform = `scale(${w / width}, ${h / height})`;
  } else {
    const original = Math.min(innerWidth / w, innerHeight / h);
    const fit = Math.min(innerWidth / width, innerHeight / height);
    screen.style.transform = `scale(${fit / original})`;
  }
}
view.onchange = () => {
  preferredView = view.value;
  try {
    localStorage.setItem("kvm.view", preferredView);
  } catch {}
  view.blur();
  sizeDesktop();
};
window.addEventListener("resize", sizeDesktop);
screen.addEventListener("resize", sizeDesktop);
sizeDesktop();

function setStatus(text, color = "wait") {
  $("status").textContent = text;
  $("dot").className = "dot " + color;
  bar.classList.toggle("busy", color !== "ok");
  updateCursor();
}
function idle(message, signedIn) {
  clearTimeout(retryTimer);
  dispose();
  toggleBar(false);
  bar.hidden = true;
  $("idle").classList.remove("hidden");
  $("key").hidden = signedIn;
  $("idleLogout").hidden = !signedIn;
  $("key").required = !signedIn;
  $("message").textContent = message;
  $("connect").disabled = false;
  $("connect").textContent = signedIn ? "Connect" : "Sign in and connect";
}
async function config() {
  const res = await fetch("/api/config", { cache: "no-store", signal: AbortSignal.timeout(5000) });
  if (res.status === 401) return null;
  if (!res.ok) throw Error("Server unavailable");
  return res.json();
}
bar.hidden = true;
config()
  .then((data) => idle("", !!data))
  .catch(() => idle("Server unavailable. Retry to connect.", true));
$("login").onsubmit = async (e) => {
  e.preventDefault();
  $("connect").disabled = true;
  try {
    if (!$("key").hidden) {
      const response = await fetch("/api/session", {
        method: "POST",
        body: $("key").value.trim(),
        signal: AbortSignal.timeout(5000),
      });
      $("key").value = "";
      if (!response.ok) return idle("Check the access key.", false);
    }
    cfg = await config();
    if (!cfg) return idle("Enter your Pi access key.", false);
    const hdCap = cfg.rtc && !!window.RTCPeerConnection ? await canReceiveDetail() : { base: false, high: false };
    cfg.hdRTC = hdCap.base || hdCap.high;
    cfg.hdHigh = hdCap.high;
    cfg.hdBase42 = !!hdCap.base42;
    cfg.hdHigh42 = !!hdCap.high42;
    $("mousemode").querySelector('[value="rel"]').disabled = !cfg.relative;
    if (!cfg.relative && mouseMode === "rel") mouseMode = $("mousemode").value = "abs";
    $("idle").classList.add("hidden");
    bar.hidden = false;
    viewer = crypto.randomUUID();
    restart();
  } catch {
    idle("Connection failed. Try again.", true);
  }
};
$("disconnect").onclick = () => idle("Disconnected", true);
$("idleLogout").onclick = $("logout").onclick = async () => {
  idle("Signing out…", false);
  try {
    if (!(await fetch("/api/session", { method: "DELETE" })).ok) throw Error();
    $("message").textContent = "Signed out";
  } catch {
    $("message").textContent = "Could not clear session. Close this browser and retry.";
  }
};
// Size the stream for the pixels being painted, including Retina displays.
// On a capable Pi this also avoids an extra software downscale and encode.
function preferDetail() {
  return (
    cfg.detailHardware &&
    cfg.hdRTC &&
    !fallback &&
    $("transport").value !== "mp4" &&
    innerWidth >= innerHeight &&
    (innerWidth * devicePixelRatio > 1280 || innerHeight * devicePixelRatio > 720)
  );
}

function restart() {
  clearTimeout(retryTimer);
  failures = 0;
  fallback = false;
  level = quality.value === "auto" ? (preferDetail() ? 3 : 2) : profiles.indexOf(quality.value);
  upgradeAfter = lastChange = performance.now();
  start(false);
}
for (const id of ["quality", "transport"])
  $(id).onchange = (e) => {
    e.target.blur();
    if (id === "quality") {
      try {
        localStorage.setItem("kvm.quality", quality.value);
      } catch {}
    }
    restart();
  };

function socket(path) {
  return new WebSocket((location.protocol === "https:" ? "wss://" : "ws://") + location.host + path);
}
function dispose() {
  const a = active;
  if (!a) return;
  if ($("imageDialog").open) $("imageDialog").close();
  dismissCapture();
  clearTimeout(a.shortcut?.timer);
  remoteText.disconnect();
  release();
  active = null;
  updateCursor();
  sizeDesktop();
  clearInterval(a.timer);
  if (a.callback) screen.cancelVideoFrameCallback(a.callback);
  a.input?.close();
  a.dcMouse?.close();
  a.dcReliable?.close();
  a.video?.close();
  a.pc?.close();
  if (a.url) URL.revokeObjectURL(a.url);
  screen.onerror = null;
  screen.srcObject = null;
  screen.removeAttribute("src");
  screen.load();
  if (document.pointerLockElement) document.exitPointerLock();
  if (kbLocked) {
    navigator.keyboard?.unlock();
    kbLocked = false;
    $("kbd").classList.remove("on");
  }
  $("stats").textContent = "";
}
function recover(a, reason) {
  if (a !== active) return;
  dispose();
  const switchToWS = a.rtc && $("transport").value === "auto";
  if (switchToWS) {
    fallback = true;
    // Auto should not force the software encoder to handle Full HD.
    if (quality.value === "auto" && level === 3) level = 2;
  }
  if (!switchToWS && ++failures > 6) return idle("Video unavailable. Check HDMI and reconnect.", true);
  setStatus(switchToWS ? "Trying WebSocket…" : reason + " · retrying");
  retryTimer = setTimeout(
    async () => {
      try {
        if (!(await config()) && !bar.hidden && !active) return idle("Session expired", false);
      } catch {}
      if (!bar.hidden && !active) start(true);
    },
    switchToWS ? 100 : Math.min(5000, 250 * 2 ** failures),
  );
}
function start(retry) {
  dispose();
  const now = performance.now();
  const fullHD = level === 3 || (level === 2 && cfg.fullHD);
  const rtc =
    (!fullHD || cfg.hdRTC) &&
    cfg.rtc &&
    !!window.RTCPeerConnection &&
    !fallback &&
    $("transport").value !== "mp4";
  const a = (active = {
    rtc,
    fullHD,
    started: now,
    tick: now,
    last: now,
    frames: 0,
    bytes: 0,
    bad: 0,
    good: 0,
    rtt: null,
    queue: [],
    pending: 0,
    rateIdx: 3,
    pointer: new AutoPointer(),
  });
  setStatus("Connecting…");
  const query = new URLSearchParams({
    id: viewer,
    transport: rtc ? "rtc" : "mp4",
    quality: profiles[level],
    retry: retry ? "1" : "0",
  });
  const ws = (a.video = socket("/ws/video?" + query));
  ws.binaryType = "arraybuffer";
  ws.onclose = (e) => {
    if (a !== active) return;
    if (e.code === 4001) idle("Another viewer took control", true);
    else recover(a, "Video lost");
  };
  screen.onerror = () => {
    if (screen.error) recover(a, "Decode error");
  };
  try {
    if (rtc) openRTC(a);
    else openMP4(a);
  } catch {
    recover(a, "Player unavailable");
  }
  if (active !== a) return;
  if (screen.requestVideoFrameCallback) {
    const frame = (now, metadata) => {
      if (a !== active) return;
      if (metadata.captureTime && metadata.captureTime <= metadata.expectedDisplayTime) {
        a.delay = Math.round(metadata.expectedDisplayTime - metadata.captureTime);
      }
      painted(a);
      a.callback = screen.requestVideoFrameCallback(frame);
    };
    a.callback = screen.requestVideoFrameCallback(frame);
  }
  a.timer = setInterval(() => monitor(a), 1000);
}
function painted(a) {
  a.frames++;
  a.last = performance.now();
  if (!document.hidden && (mouseMode === "abs" || view.value !== "original")) {
    const samples = a.pointer.samples;
    a.pointer.frame(screen, a.last);
    if (samples !== a.pointer.samples) sizeDesktop();
  }
  if (a.input) return;
  const input = (a.input = socket("/ws/input?id=" + viewer));
  input.onopen = () => {
    if (a !== active) return;
    a.pong = performance.now();
    setStatus("Live", "ok");
  };
  input.onclose = () => recover(a, "Input lost");
  input.onmessage = (e) => {
    const m = JSON.parse(e.data);
    if (a === active && m.t?.startsWith("clip")) remoteText.message(m);
    if (m.t === "shortcutSent" && a === active) shortcutSent(a, m);
    if (m.t === "pasted" && a === active) pasted(m);
    if (m.t === "ping") {
      a.pong = performance.now();
      if (a.dcReliable?.readyState !== "open") a.rtt = Math.round(a.pong - m.x);
    }
  };
}
// Chrome often advertises a default level of 3.1 even with a 1080p decoder.
// Check both High (sharper text) and Constrained Baseline 1080p decode support.
async function canReceiveDetail() {
  const probe = async (profile, framerate) => {
    try {
      const video = {
        contentType: `video/H264;profile-level-id=${profile};packetization-mode=1`,
        width: 1920,
        height: 1080,
        bitrate: 10000000,
        framerate,
      };
      const info = await Promise.race([
        navigator.mediaCapabilities.decodingInfo({ type: "webrtc", video }),
        new Promise((resolve) => setTimeout(() => resolve(null), 1200)),
      ]);
      return !!info?.supported;
    } catch {
      return false;
    }
  };
  const [high42, chigh42, base42, high, chigh, base] = await Promise.all([
    probe("64002a", 50),
    probe("640c2a", 50),
    probe("42e02a", 50),
    probe("640028", 30),
    probe("640c28", 30),
    probe("42e028", 30),
  ]);
  return {
    high: high42 || chigh42 || high || chigh,
    base: base42 || base,
    high42: high42 || chigh42,
    base42,
  };
}

function detailOffer(description) {
  // RFC 6184 defines max-recv-level as profile-iop followed by level_idc.
  // Preserve the original payload IDs, profile, ICE credentials and local SDP.
  const baseLvl = cfg?.hdBase42 ? "e02a" : "e028";
  const highLvl = cfg?.hdHigh42 ? "002a" : "0028";
  const chighLvl = cfg?.hdHigh42 ? "0c2a" : "0c28";
  const sdp = description.sdp.replace(/^a=fmtp:\d+ [^\r\n]+/gm, (line) => {
    if (!/packetization-mode=1/.test(line) || /max-recv-level=/i.test(line)) return line;
    if (/profile-level-id=42e01f/i.test(line)) return line + ";max-recv-level=" + baseLvl;
    if (cfg?.hdHigh && /profile-level-id=640c1f/i.test(line)) return line + ";max-recv-level=" + chighLvl;
    if (cfg?.hdHigh && /profile-level-id=64001f/i.test(line)) return line + ";max-recv-level=" + highLvl;
    return line;
  });
  return { type: description.type, sdp };
}

function openRTC(a) {
  const pc = (a.pc = new RTCPeerConnection({ iceServers: [] }));
  // Direct peer-to-peer input channels: unordered UDP for mouse moves (zero HOL stall),
  // reliable ordered for clicks, wheel, keyboard and direct RTT pings.
  const dcRel = (a.dcReliable = pc.createDataChannel("input-reliable", { ordered: true }));
  const dcMouse = (a.dcMouse = pc.createDataChannel("input-mouse", { ordered: false, maxRetransmits: 0 }));
  dcRel.onmessage = (e) => {
    if (a !== active) return;
    try {
      const m = JSON.parse(e.data);
      if (m.t === "ping") {
        a.pong = performance.now();
        a.rtt = Math.round(a.pong - m.x);
      }
    } catch {}
  };
  dcRel.onopen = () => {
    if (a === active) send({ t: "ping", x: performance.now() });
  };
  dcMouse.onerror = dcRel.onerror = () => {};
  const rx = pc.addTransceiver("video", { direction: "recvonly" });
  const codecs = RTCRtpReceiver.getCapabilities?.("video")?.codecs.filter(
    (c) =>
      c.mimeType.toLowerCase() === "video/h264" &&
      c.sdpFmtpLine?.includes("packetization-mode=1") &&
      (!a.fullHD ||
        /profile-level-id=42e0/i.test(c.sdpFmtpLine) ||
        (cfg?.hdHigh && /profile-level-id=640[0c]/i.test(c.sdpFmtpLine))),
  );
  if (a.fullHD && !codecs?.length) throw Error("No compatible H.264 decoder");
  if (codecs?.length) {
    if (a.fullHD && cfg?.hdHigh) {
      codecs.sort((x, y) => {
        const xh = /profile-level-id=640[0c]/i.test(x.sdpFmtpLine || "") ? 0 : 1;
        const yh = /profile-level-id=640[0c]/i.test(y.sdpFmtpLine || "") ? 0 : 1;
        return xh - yh;
      });
    }
    rx.setCodecPreferences?.(codecs);
  }
  pc.ontrack = (e) => {
    if (a !== active) return;
    if (e.receiver) {
      if ("playoutDelayHint" in e.receiver) e.receiver.playoutDelayHint = 0;
      if ("jitterBufferTarget" in e.receiver) e.receiver.jitterBufferTarget = 0;
    }
    screen.srcObject = new MediaStream([e.track]);
    screen.play().catch(() => {});
  };
  pc.onconnectionstatechange = () => {
    if (pc.connectionState === "failed") recover(a, "Media path lost");
  };
  a.video.onopen = async () => {
    try {
      await pc.setLocalDescription(await pc.createOffer());
      // The browser initiates checks against the server's gathered candidates.
      if (a === active)
        a.video.send(JSON.stringify(a.fullHD ? detailOffer(pc.localDescription) : pc.localDescription));
    } catch {
      recover(a, "Offer failed");
    }
  };
  a.video.onmessage = (e) => {
    if (a === active)
      pc.setRemoteDescription(JSON.parse(e.data)).catch(() => recover(a, "Negotiation failed"));
  };
}
function openMP4(a) {
  const MSE = window.MediaSource || window.ManagedMediaSource;
  if (!MSE) return idle("H.264 playback unavailable", true);
  const ms = (a.ms = new MSE());
  screen.disableRemotePlayback = true;
  screen.src = a.url = URL.createObjectURL(ms);
  ms.addEventListener("sourceopen", () => pump(a), { once: true });
  a.video.onmessage = (e) => {
    if (a !== active) return;
    const bytes = new Uint8Array(e.data);
    a.bytes += bytes.length;
    a.pending += bytes.length;
    if (a.pending > 2 * 1024 * 1024) return recover(a, "Decoder backed up");
    a.queue.push(bytes);
    pump(a);
  };
}
// A removal is asynchronous too. Leave bytes queued until updateend and retain
// whole fragments across arbitrary socket boundaries.
function pump(a) {
  if (active !== a || a.ms.readyState !== "open" || a.sb?.updating || !a.pending) return;
  try {
    if (a.sb && screen.buffered.length) {
      const start = screen.buffered.start(0);
      if (screen.currentTime - start > 12) {
        a.sb.remove(start, screen.currentTime - 8);
        return;
      }
    }
    const data = new Uint8Array(a.pending);
    let offset = 0;
    for (const chunk of a.queue) {
      data.set(chunk, offset);
      offset += chunk.length;
    }
    if (!a.sb) {
      // Read the profile, constraint flags and level from the actual AVC configuration.
      let i = 0;
      for (; i + 8 <= data.length; i++) {
        if (
          data[i] === 97 &&
          data[i + 1] === 118 &&
          data[i + 2] === 99 &&
          data[i + 3] === 67 &&
          data[i + 4] === 1
        )
          break;
      }
      if (i + 8 > data.length) return;
      const hex = Array.from(data.slice(i + 5, i + 8), (b) => b.toString(16).padStart(2, "0")).join("");
      a.sb = a.ms.addSourceBuffer('video/mp4; codecs="avc1.' + hex + '"');
      a.sb.onerror = () => recover(a, "Buffer error");
      a.sb.onupdateend = () => {
        if (active !== a) return;
        catchUp(a);
        pump(a);
      };
    }
    a.sb.appendBuffer(data);
    a.queue.length = a.pending = 0;
  } catch {
    recover(a, "Player reset");
  }
}
function catchUp(a) {
  const b = screen.buffered;
  if (!b.length || screen.seeking) return;
  const end = b.end(b.length - 1),
    lag = end - screen.currentTime;
  if (lag > 0.25 || screen.currentTime < b.start(b.length - 1) - 0.015) {
    screen.currentTime = Math.max(b.start(b.length - 1), end - 0.11);
    a.jumps = (a.jumps || 0) + 1;
  }
  if (screen.paused) screen.play().catch(() => {});
}
async function monitor(a) {
  if (a !== active) return;
  if (document.hidden) {
    send({ t: "ping", x: performance.now() });
    if (a.dcReliable?.readyState === "open" && a.input?.readyState === WebSocket.OPEN) {
      a.input.send('{"t":"ka"}');
    }
    return;
  }
  const now = performance.now();
  if (!screen.requestVideoFrameCallback && screen.readyState >= 2 && screen.currentTime !== a.time) {
    a.time = screen.currentTime;
    painted(a);
    const count = screen.getVideoPlaybackQuality?.().totalVideoFrames;
    a.frames = count ? count - (a.total || 0) : [15, 24, cfg.fps, 30][level];
    a.total = count;
  }
  if (now - a.last > 1100) {
    if (a.pong && !a.waiting) release();
    a.waiting = true;
    setStatus("Waiting for video");
  } else if (a.pong) {
    a.waiting = false;
    setStatus("Live", "ok");
  }
  if (now - a.last > (a.input ? 2800 : 6000)) return recover(a, "Video stalled");
  if (!a.pong) {
    if (now - a.started > 9000) recover(a, "Input unavailable");
    return;
  }
  if (now - a.pong > 4500) return recover(a, "Input stalled");
  send({ t: "ping", x: now });
  if (a.dcReliable?.readyState === "open" && a.input?.readyState === WebSocket.OPEN) {
    a.input.send('{"t":"ka"}');
  }
  const seconds = (now - a.tick) / 1000;
  const fps = Math.round(a.frames / seconds);
  a.tick = now;
  a.frames = 0;
  let loss = 0,
    jbMs = null,
    bytes = a.bytes;
  if (a.pc) {
    try {
      const stats = await a.pc.getStats();
      if (a !== active) return;
      stats.forEach((s) => {
        if (s.type !== "inbound-rtp" || s.kind !== "video") return;
        bytes = s.bytesReceived;
        const lost = Math.max(0, s.packetsLost - (a.lost || 0));
        loss = lost / Math.max(1, lost + s.packetsReceived - (a.received || 0));
        a.lost = s.packetsLost;
        a.received = s.packetsReceived;
        const jbDelta = (s.jitterBufferDelay || 0) - (a.jbDelay || 0);
        const jbCnt = (s.jitterBufferEmittedCount || 0) - (a.jbCount || 0);
        a.jbDelay = s.jitterBufferDelay || 0;
        a.jbCount = s.jitterBufferEmittedCount || 0;
        if (jbCnt > 0) jbMs = Math.round((jbDelta / jbCnt) * 1000);
      });
    } catch {
      return;
    }
  }
  const rate = ((bytes - (a.prev || 0)) * 8) / 1e6 / seconds;
  a.prev = bytes;
  const buffer =
    !a.rtc && screen.buffered.length
      ? Math.max(
          0,
          Math.round(1000 * (screen.buffered.end(screen.buffered.length - 1) - screen.currentTime)),
        )
      : null;
  const timing =
    a.delay != null
      ? a.delay + " ms video estimate"
      : jbMs != null
        ? jbMs + " ms buffer"
        : buffer != null
          ? buffer + " ms buffered"
          : "";
  $("stats").textContent = [
    a.rtc
      ? a.fullHD && cfg.zeroCopy
        ? "WebRTC · V4L2"
        : a.fullHD && cfg.detailHardware
          ? "WebRTC · HW"
          : "WebRTC"
      : "WebSocket",
    screen.videoHeight + "p",
    fps + " fps",
    rate.toFixed(2) + " Mb/s",
    a.rtt === null ? "…" : a.rtt + " ms RTT",
    timing,
  ]
    .filter(Boolean)
    .join(" · ");
  if (now - a.started < 5000) return;
  failures = 0;
  if (quality.value !== "auto") return;
  const expected = a.rtc && a.fullHD && cfg.zeroCopy ? 24 : [15, 24, cfg.fps, 30][level];
  const poor = loss > 0.035 || a.rtt > 220 || fps < expected * 0.72 || a.jumps >= 2;
  const congested = poor || (jbMs !== null && jbMs > 40);
  a.jumps = 0;
  // Mild jitter steers live V4L2 bitrate only; never demote to software 720p unless link is truly poor.
  a.bad = poor ? a.bad + 1 : Math.max(0, a.bad - 1);
  a.jbBad = congested ? (a.jbBad || 0) + 1 : Math.max(0, (a.jbBad || 0) - 1);
  a.good =
    !congested && loss < 0.01 && a.rtt < 90 && (jbMs === null || jbMs < 22) && fps >= expected * 0.9
      ? a.good + 1
      : 0;
  // On zero-copy V4L2 M2M, adapt bitrate live without restarting the encoder.
  if (a.rtc && a.fullHD && cfg.zeroCopy && a.video?.readyState === WebSocket.OPEN) {
    const ladder = [2000000, 3500000, 6000000, 10000000, 14000000];
    if (a.jbBad >= 2 && a.rateIdx > 0) {
      a.rateIdx--;
      a.bad = 0;
      a.jbBad = 0;
      a.good = 0;
      upgradeAfter = now + 20000;
      a.video.send(JSON.stringify({ t: "bitrate", bps: ladder[a.rateIdx] }));
      return;
    }
    if (
      a.good >= 15 &&
      now > upgradeAfter &&
      a.rateIdx < ladder.length - 1 &&
      (a.rateIdx + 1 < ladder.length - 1 || a.rtt < 35)
    ) {
      a.rateIdx++;
      a.good = 0;
      a.video.send(JSON.stringify({ t: "bitrate", bps: ladder[a.rateIdx] }));
      return;
    }
  }
  if (now - lastChange < 9000) return;
  if (a.bad >= 3 && level > 0) {
    level--;
    upgradeAfter = now + 120000;
  } else if (
    level < 3 &&
    a.good >= 45 &&
    now > upgradeAfter &&
    (level < 2 || preferDetail() || (!cfg.detailHardware && a.rtt < 35 && (!a.rtc || cfg.hdRTC)))
  ) {
    level++;
  } else return;
  lastChange = now;
  start(true);
}

// Only send controls when the current viewer has a fresh frame.
// On WebRTC, route interactive mouse/keyboard/ping directly to the Pi over DataChannels.
function send(msg, unreliable = false) {
  const a = active;
  if (!a) return;
  if (msg.t !== "kr" && msg.t !== "ping" && performance.now() - a.last > 1100) return;
  const directType = msg.t === "ma" || msg.t === "mr" || msg.t === "k" || msg.t === "kr" || msg.t === "ping";
  const payload = JSON.stringify(msg);
  if (directType && unreliable && a.dcMouse?.readyState === "open") {
    a.dcMouse.send(payload);
  } else if (directType && a.dcReliable?.readyState === "open") {
    a.dcReliable.send(payload);
  } else if (a.input?.readyState === WebSocket.OPEN) {
    a.input.send(payload);
  } else {
    return;
  }
  if (msg.t === "ma" && mouseMode === "abs") {
    a.pointer.observe(msg, performance.now(), Math.max(300, (a.rtt || 0) + 200, (a.delay || 0) + 100));
  }
}
function release() {
  cancelPaste();
  scrollGesture = null;
  cancelAnimationFrame(motionFrame);
  motionFrame = 0;
  motion = null;
  active?.pointer.resetMotion();
  send({ t: "kr" });
}
function flushMotion() {
  if (!motion) return;
  const m = motion;
  motion = null;
  send(m, m.w === 0 && m.b === (active?.lastButtons || 0));
  if (active) active.lastButtons = m.b;
}
function motionTick() {
  motionFrame = 0;
  if (!motion) return;
  const ch = active?.dcMouse?.readyState === "open" ? active.dcMouse : active?.input;
  if (ch?.bufferedAmount > 2048) motionFrame = requestAnimationFrame(motionTick);
  else flushMotion();
}
window.addEventListener("blur", release);
window.addEventListener("pagehide", () => idle("Disconnected", true));
document.addEventListener("visibilitychange", () => {
  if (document.hidden) release();
  else if (active) {
    if (active.sb) catchUp(active);
    if (active.pong && performance.now() - active.pong > 4500) recover(active, "Resuming");
  }
});
window.addEventListener("offline", release);
window.addEventListener("online", () => {
  if (!bar.hidden && !active) {
    clearTimeout(retryTimer);
    start(true);
  }
});
const passthrough = new Set(["F5", "F11", "F12"]);
for (const event of ["keydown", "keyup"]) {
  window.addEventListener(event, (e) => {
    if (!active?.pong || document.querySelector("dialog[open]") || e.target.closest?.("input,select,button,textarea")) return;
    if (e.code === "Escape") dismissCapture();
    if (pasteKey(e)) return;
    if (!kbLocked && passthrough.has(e.code)) return;
    e.preventDefault();
    if (e.code === "KeyC" && e.metaKey && !e.shiftKey && !e.altKey && !e.ctrlKey) {
      if (event === "keydown" && !e.repeat) macShortcut("copy");
      return;
    }
    if (!e.repeat) send({ t: "k", a: event === "keydown" ? "d" : "u", c: e.code });
  });
}
function pointer(e, move = false, w = 0) {
  if (mouseMode === "off" || !active?.pong || active.waiting) return;
  let msg;
  if (mouseMode === "rel") {
    if (document.pointerLockElement !== screen) return;
    msg = {
      t: "mr",
      dx: move ? Math.round(e.movementX) : 0,
      dy: move ? Math.round(e.movementY) : 0,
      b: e.buttons,
      w,
    };
  } else
    msg = {
      t: "ma",
      ...mapPointer(videoPoint(screen, e), mouseMode === "abs" ? active.pointer.bounds : null),
      b: e.buttons,
      w,
    };
  if (!move) {
    flushMotion();
    if (active) active.lastButtons = msg.b;
    send(msg);
    return;
  }
  if (motion && motion.b !== msg.b) flushMotion();
  if (motion && msg.t === "mr") {
    msg.dx += motion.dx;
    msg.dy += motion.dy;
  }
  motion = msg;
  if (!motionFrame) motionFrame = requestAnimationFrame(motionTick);
}
screen.addEventListener("pointermove", (e) => pointer(e, true));
screen.addEventListener("pointerdown", (e) => {
  toggleBar(false);
  if (pasteJob) release();
  e.preventDefault();
  document.activeElement?.blur();
  if (mouseMode === "rel" && document.pointerLockElement !== screen) {
    screen.requestPointerLock();
    return;
  }
  screen.setPointerCapture(e.pointerId);
  pointer(e);
});
screen.addEventListener("pointerup", (e) => pointer(e));
screen.addEventListener("pointercancel", release);
document.addEventListener("pointerlockchange", release);
screen.addEventListener("contextmenu", (e) => e.preventDefault());
// USB wheel reports are whole notches. Trackpads send many small pixel deltas,
// including momentum events after the fingers lift.
let scrollGesture = null;
function wheelStep(e) {
  const { deltaMode, deltaX, deltaY, timeStamp } = e;
  if (!deltaY || Math.abs(deltaX) > Math.abs(deltaY) || e.ctrlKey) {
    scrollGesture = null;
    return 0;
  }
  const direction = -Math.sign(deltaY);
  if (deltaMode !== WheelEvent.DOM_DELTA_PIXEL) {
    // Line and page mode already represent discrete wheel actions.
    scrollGesture = null;
    return direction;
  }
  const pixelsPerStep = 80;
  if (
    !scrollGesture ||
    direction !== scrollGesture.direction ||
    timeStamp - scrollGesture.last > 200
  ) {
    scrollGesture = { direction, pixels: 0, sent: -Infinity };
  }
  const g = scrollGesture;
  g.last = timeStamp;
  g.pixels += Math.min(Math.abs(deltaY), pixelsPerStep);
  if (g.pixels < pixelsPerStep) return 0;
  // Discard excess steps during a flick. Never queue scrolling for later.
  g.pixels -= pixelsPerStep;
  if (timeStamp - g.sent < 50) return 0;
  g.sent = timeStamp;
  return direction;
}
screen.addEventListener(
  "wheel",
  (e) => {
    e.preventDefault();
    if (!active?.pong || active.waiting || mouseMode === "off") return;
    const step = wheelStep(e);
    if (step) pointer(e, false, step);
  },
  { passive: false },
);
$("mousemode").onchange = (e) => {
  release();
  mouseMode = e.target.value;
  updateCursor();

  e.target.blur();
  if (document.pointerLockElement) document.exitPointerLock();
};
bar.addEventListener("pointerdown", release);
bar.addEventListener("click", (e) => {
  if (e.target.tagName === "BUTTON") e.target.blur();
});
const imageDialog = $("imageDialog");
$("images").onclick = () => {
  release();
  if (document.pointerLockElement) document.exitPointerLock();
  imageDialog.showModal();
};
$("closeImages").onclick = () => imageDialog.close();
imageDialog.addEventListener("close", () => {
  $("images").blur();
  toggleBar(false);
});
// A screenshot shortcut only confirms a USB delivery. Never assume what the
// remote clipboard contains or paste into a field without an explicit gesture.
let captureTimer;
function dismissCapture() {
  clearTimeout(captureTimer);
  $("captureActions").hidden = true;
  if (active) active.selectingArea = false;
}
function showCapture() {
  dismissCapture();
  $("captureActions").hidden = false;
  captureTimer = setTimeout(dismissCapture, 45000);
}
screen.addEventListener("pointerup", (e) => {
  if (active?.selectingArea && e.button === 0) showCapture();
});
screen.addEventListener("pointercancel", dismissCapture);
$("dismissCapture").onclick = dismissCapture;
function macShortcut(action) {
  imageDialog.close();
  release();
  if (!pasteReady()) {
    pasteNotice("Shortcut skipped. Wait for live video and try again.");
    return;
  }
  dismissCapture();
  const a = active;
  clearTimeout(a.shortcut?.timer);
  const seq = (a.shortcutSeq = (a.shortcutSeq || 0) + 1);
  a.shortcut = { action, seq, timer: setTimeout(() => {
    a.shortcut = null;
    pasteNotice("No keyboard confirmation. Check the remote Mac before retrying.");
  }, 4000) };
  a.input.send(JSON.stringify({ t: "macShortcut", a: action, seq }));
}
function shortcutSent(a, msg) {
  if (a.shortcut?.seq !== msg.seq) return;
  const { timer, action } = a.shortcut;
  clearTimeout(timer);
  a.shortcut = null;
  if (!msg.ok) return pasteNotice("Could not send the shortcut. Check the Pi’s USB keyboard.");
  if (action === "area") {
    a.selectingArea = true;
    captureTimer = setTimeout(dismissCapture, 60000);
  } else if (action === "screen") {
    showCapture();
  } else if (action === "paste") {
    pasteNotice("⌘V sent to the remote Mac. Check the chat for an attachment.");
  } else if (action === "saveArea") {
    pasteNotice("Drag to capture. Attach the saved file with the chat’s + button.");
  }
}
// Open the remote Mac's own toolbar. macOS handles selection, recording and saving.
$("recordScreen").onclick = $("recordMac").onclick = () => {
  toggleBar(false);
  macShortcut("recordControls");
};
$("captureArea").onclick = () => macShortcut("area");
$("captureScreen").onclick = () => macShortcut("screen");
$("saveArea").onclick = () => macShortcut("saveArea");
$("pasteCapture").onclick = $("pasteRemote").onclick = () => macShortcut("paste");
$("ctrlaltdel").addEventListener("click", () => {
  for (const c of ["ControlLeft", "AltLeft", "Delete"]) send({ t: "k", a: "d", c });
  const owner = active;
  setTimeout(() => {
    if (owner === active) release();
  }, 100);
});
$("full").addEventListener("click", async () => {
  if (!document.fullscreenElement) {
    await document.documentElement.requestFullscreen();
    if (navigator.keyboard && navigator.keyboard.lock) {
      try {
        await navigator.keyboard.lock();
        kbLocked = true;
      } catch (_) {}
    }
  } else {
    document.exitFullscreen();
  }
});
$("kbd").addEventListener("click", async () => {
  if (!document.fullscreenElement) await document.documentElement.requestFullscreen();
  if (navigator.keyboard && navigator.keyboard.lock) {
    try {
      await navigator.keyboard.lock();
      kbLocked = true;
      $("kbd").classList.add("on");
    } catch (_) {}
  }
});
document.addEventListener("fullscreenchange", () => {
  if (!document.fullscreenElement) {
    kbLocked = false;
    if (navigator.keyboard && navigator.keyboard.unlock) navigator.keyboard.unlock();
  }
});

// Keep the remote menu bar clickable, even while the controls are open.
function toggleBar(open) {
  bar.classList.toggle("show", open);
  $("barToggle").setAttribute("aria-expanded", String(open));
  updateCursor();
}
updateCursor();
const handle = $("barToggle");
let handleDrag, moved = false;
handle.onpointerdown = (e) => {
  if (!e.isPrimary || e.button !== 0) return;
  release();
  moved = false;
  handleDrag = { id: e.pointerId, start: e.clientY, top: handle.offsetTop };
  handle.setPointerCapture(e.pointerId);
};
handle.onpointermove = (e) => {
  if (handleDrag?.id !== e.pointerId) return;
  const dy = e.clientY - handleDrag.start;
  if (!moved && Math.abs(dy) < 5) return;
  moved = true;
  const y = Math.min(innerHeight - 30, Math.max(75, handleDrag.top + dy));
  handle.style.setProperty("--button-y", (100 * y) / innerHeight + "%");
};
handle.onlostpointercapture = () => { handleDrag = null; };
handle.onclick = (e) => {
  if (!moved || !e.detail) toggleBar(!bar.classList.contains("show"));
  handle.blur();
};

// Register the service worker for installability (PWA).
if ("serviceWorker" in navigator)
  navigator.serviceWorker.register("sw.js", { updateViaCache: "none" }).catch(() => {});
