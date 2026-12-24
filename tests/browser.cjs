// Run against a throwaway, loopback-only KVM with synthetic video and no HID.
const { chromium } = require("playwright");
const { spawn } = require("node:child_process");
const { randomBytes } = require("node:crypto");
const assert = require("node:assert/strict");
const key = randomBytes(32).toString("hex");
const addr = "127.0.0.1:19489";
const url = "http://" + addr;
const server = spawn(
  "./pocket-kvm",
  [
    "-addr",
    addr,
    "-ffmpeg",
    __dirname + "/source.py",
    "-hid-keyboard",
    "",
    "-hid-mouse",
    "",
    "-hid-mouse-rel",
    "",
  ],
  {
    stdio: "inherit",
    env: { ...process.env, KVM_KEY: key, XDG_CONFIG_HOME: __dirname },
  },
);
async function run() {
  const b = await chromium.launch();
  const errors = [];
  try {
    const context = await b.newContext();
    const p = await context.newPage();
    p.on("pageerror", (e) => errors.push(e.message));
    await p.goto(url);
    await p.fill("#key", key);
    await p.click("#connect");
    await p.waitForFunction(() => document.getElementById("stats").textContent.includes("WebRTC"));
    assert.equal(await p.locator("video").evaluate((v) => v.videoHeight), 720);
    console.log("WebRTC rendered");
    const messages = [];
    p.on("websocket", (ws) => {
      if (ws.url().includes("/ws/input"))
        ws.on("framesent", (f) => messages.push(JSON.parse(f.payload)));
    });
    await p.selectOption("#transport", "mp4", { force: true });
    await p.waitForFunction(() => document.querySelector("video").currentTime > 15);
    assert.match(await p.textContent("#stats"), /WebSocket/);
    console.log("MP4 passed the 12s buffer trim");
    await p.evaluate(() => {
      for (let i = 1; i <= 80; i++)
        document.querySelector("video").dispatchEvent(new PointerEvent("pointermove", { clientX: i }));
    });
    await p.waitForTimeout(120);
    assert.equal(messages.filter((m) => m.t === "ma").length, 1);
    // Simulate a mirrored desktop inset five CSS pixels at each horizontal edge.
    // Both calibration clicks must stay inside this browser.
    messages.length = 0;
    await p.evaluate(() => document.getElementById("align").click());
    await p.waitForTimeout(600);
    await p.mouse.click(132, 72);
    await p.waitForTimeout(600);
    await p.mouse.click(1148, 648);
    await p.waitForSelector("#alignment", { state: "hidden" });
    await p.waitForTimeout(80);
    const refs = messages.filter((m) => m.t === "ma");
    assert.deepEqual(
      refs.map((m) => [m.x, m.y, m.b]),
      [
        [0.1, 0.1, 0],
        [0.9, 0.9, 0],
      ],
    );
    assert.equal(await p.evaluate(() => !!localStorage.getItem(calibrationKey)), true);
    async function checkPoints(points) {
      for (const [x, y, expectedX, expectedY] of points) {
        const before = messages.length;
        await p.mouse.move(x, y);
        await p.waitForTimeout(80);
        const msg = messages.slice(before).find((m) => m.t === "ma");
        assert(msg, "missing mouse report at " + [x, y]);
        assert(
          Math.abs(msg.x - expectedX) < 1e-6 && Math.abs(msg.y - expectedY) < 1e-6,
          JSON.stringify(msg),
        );
      }
    }
    await checkPoints([
      [5, 360, 0, 0.5],
      [640, 360, 0.5, 0.5],
      [1275, 360, 1, 0.5],
      [132, 144, 0.1, 0.2],
    ]);
    await p.setViewportSize({ width: 1440, height: 720 });
    await checkPoints([
      [85, 360, 0, 0.5],
      [720, 360, 0.5, 0.5],
      [1355, 360, 1, 0.5],
    ]);
    await p.setViewportSize({ width: 1280, height: 800 });
    await checkPoints([
      [640, 400, 0.5, 0.5],
      [132, 112, 0.1, 0.1],
      [1275, 759, 1, 1],
    ]);
    await p.evaluate(() => document.getElementById("align").click());
    await p.click("#resetAlignment");
    assert.equal(await p.evaluate(() => localStorage.getItem(calibrationKey)), null);
    await checkPoints([
      [0, 400, 0, 0.5],
      [1279, 400, 1, 0.5],
    ]);
    console.log("Cursor alignment, letterboxing, reset and local-only clicks passed");
    // Silently stop video delivery. The presentation watchdog must restart it.
    await p.evaluate(() => {
      active.video.onmessage = null;
      window.stalled = active.video;
    });
    await p.waitForFunction(
      () =>
        active?.video &&
        active.video !== window.stalled &&
        active.pong &&
        document.querySelector("video").currentTime > 1,
    );
    console.log("Stall recovered");
    const q = await context.newPage();
    q.on("pageerror", (e) => errors.push(e.message));
    await q.addInitScript(() => {
      RTCPeerConnection.prototype.createOffer = () => Promise.reject(Error("simulate unreachable RTC"));
    });
    await q.goto(url);
    await q.click("#connect");
    await q.waitForFunction(() => document.getElementById("stats").textContent.includes("WebSocket"));
    await p.waitForFunction(() => !document.querySelector("#idle").classList.contains("hidden"));
    assert.equal(await p.textContent("#message"), "Another viewer took control");
    console.log("Fallback and viewer takeover passed");
    await q.evaluate(() => {
      active.rtt = 350;
      active.pong = performance.now();
      active.input.onmessage = () => {
        active.pong = performance.now();
      };
    });
    await q.waitForFunction(
      () => level === 1 && active?.pong && document.querySelector("video").currentTime > 1,
    );
    console.log("Adaptive downshift passed");
    await q.evaluate(() => document.querySelector("#logout").click());
    await q.waitForFunction(() => document.querySelector("#message").textContent === "Signed out");
    assert.equal((await context.request.get(url + "/api/config")).status(), 401);
    assert.deepEqual(errors, []);
  } finally {
    await b.close();
  }
}
run()
  .catch((e) => {
    console.error(e);
    process.exitCode = 1;
  })
  .finally(() => server.kill());
