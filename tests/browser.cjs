// Run against a throwaway, loopback-only KVM with synthetic video and a mock keyboard.
const { chromium } = require("playwright");
const { spawn } = require("node:child_process");
const { randomBytes } = require("node:crypto");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const mock = fs.mkdtempSync(require("node:path").join(require("node:os").tmpdir(), "kvm-usb-"));
const keyboard = mock + "/reports";
fs.writeFileSync(keyboard, "");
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
    keyboard,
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
    async function checkEncodedBorders() {
      await p.waitForFunction(() => active.pointer.samples >= 5);
      const inset = await p.evaluate(() => active.pointer.bounds.x?.[0] * 1280);
      console.log("Encoded inset", inset);
      assert(Math.abs(inset - 6) <= 1, "compressed side borders were not detected");
    }
    await checkEncodedBorders();
    assert.equal(await p.inputValue("#view"), "fill");
    const rect = await p.locator("video").boundingBox();
    assert(Math.abs(rect.width - (1280 * 1280) / (1280 - 12)) < 3, "encoded side bars still visible");
    console.log("WebRTC rendered");
    await p.selectOption("#quality", "detail", { force: true });
    await p.waitForFunction(
      () =>
        active?.rtc &&
        active.pong &&
        document.querySelector("video").videoHeight === 1080 &&
        document.querySelector("video").currentTime > 2,
    );
    assert.equal(await p.locator("video").evaluate((v) => v.videoWidth), 1920);
    assert.match(await p.textContent("#stats"), /WebRTC.*1080p/);
    await p.waitForFunction(() => active?.dcReliable?.readyState === "open" && active?.dcMouse?.readyState === "open");
    const beforeKey = fs.statSync(keyboard).size;
    await p.keyboard.press("KeyA");
    await p.waitForTimeout(80);
    assert(fs.statSync(keyboard).size > beforeKey, "WebRTC DataChannel key did not reach USB keyboard");
    assert.equal(await p.locator("#screen").evaluate((el) => el.classList.contains("nocursor")), true);
    await p.click("#barToggle");
    assert.equal(await p.locator("#screen").evaluate((el) => el.classList.contains("nocursor")), false);
    await p.click("#hideCursor");
    await p.click("#barToggle");
    assert.equal(await p.locator("#screen").evaluate((el) => el.classList.contains("nocursor")), false);
    await p.click("#barToggle");
    await p.click("#hideCursor");
    await p.click("#barToggle");
    assert.equal(await p.locator("#screen").evaluate((el) => el.classList.contains("nocursor")), true);
    console.log("Full HD WebRTC, direct DataChannel input and Hide cursor toggle passed");
    await p.selectOption("#transport", "mp4", { force: true });
    await p.waitForFunction(
      () => active && !active.rtc && active.pong && document.querySelector("video").videoHeight === 1080,
    );
    const messages = [];
    p.on("websocket", (ws) => {
      if (ws.url().includes("/ws/input"))
        ws.on("framesent", (f) => messages.push(JSON.parse(f.payload)));
    });
    await p.selectOption("#quality", "balanced", { force: true });
    await p.waitForFunction(() => document.querySelector("video").videoHeight === 720);
    await checkEncodedBorders();
    await p.waitForFunction(() => document.querySelector("video").currentTime > 15);
    assert.match(await p.textContent("#stats"), /WebSocket/);
    console.log("MP4 passed the 12s buffer trim");
    await p.mouse.move(20, 12);
    assert(await p.isHidden("#bar"));
    for (const x of [20, 640, 1250]) {
      await p.mouse.move(x, 12);
      assert.equal(await p.evaluate((x) => document.elementFromPoint(x, 12).id, x), "screen");
    }
    messages.length = 0;
    await p.mouse.click(20, 12);
    await p.waitForTimeout(100);
    assert(messages.some((m) => m.t === "ma" && m.b === 1));
    assert.equal(messages.filter((m) => m.t === "ma").at(-1).b, 0);
    await p.click("#barToggle");
    assert(await p.isVisible("#bar"));
    const barBox = await p.locator("#bar").boundingBox();
    assert(barBox.y === 0 && barBox.height <= 42, "toolbar should sit as a single-row top header");
    messages.length = 0;
    await p.mouse.click(20, 80);
    await p.waitForTimeout(100);
    assert(await p.isHidden("#bar"));
    assert(messages.some((m) => m.t === "ma" && m.b === 1));
    assert.equal(messages.filter((m) => m.t === "ma").at(-1).b, 0);
    await p.click("#barToggle");
    await p.click("#barToggle");
    assert(await p.isHidden("#bar"));
    messages.length = 0;
    const handle = await p.locator("#barToggle").boundingBox();
    const x = handle.x + 10, y = handle.y + 15;
    await p.mouse.move(x, y);
    await p.mouse.down();
    await p.mouse.move(x, y + 120, { steps: 5 });
    await p.mouse.up();
    assert(await p.isHidden("#bar"));
    assert.equal(await p.evaluate(([x,y]) => document.elementFromPoint(x,y).id, [x,y]), "screen");
    await p.mouse.down();
    await p.mouse.move(x, y, { steps: 5 });
    await p.mouse.up();
    assert(await p.isHidden("#bar"));
    messages.length = 0;
    console.log("Menu-bar hover, remote Apple menu click and draggable controls passed");
    for (const id of ["recordMac", "recordScreen"]) {
      const beforeRecord = fs.statSync(keyboard).size;
      await p.click("#barToggle");
      if (id === "recordScreen") {
        await p.click("#images");
        assert.equal(await p.locator("#captureScreen + #recordScreen").count(), 1);
      }
      await p.click("#" + id);
      await p.waitForFunction(() => !active.shortcut);
      assert(await p.isHidden("#bar"));
      assert(await p.isHidden("#imageDialog"));
      assert(await p.isHidden("#captureActions"));
      assert.deepEqual(messages.filter((m) => m.t === "macShortcut").map((m) => m.a), ["recordControls"]);
      const reports = fs.readFileSync(keyboard).subarray(beforeRecord);
      const keys = [];
      for (let i = 0; i < reports.length; i += 8) {
        if (reports[i + 2]) keys.push([reports[i], reports[i + 2]]);
      }
      assert.deepEqual(keys, [[10, 34]]); // Shift + Command + 5, no Control or automatic Enter.
      assert.deepEqual(reports.subarray(-8), Buffer.alloc(8));
      messages.length = 0;
    }
    console.log("Toolbar and Images buttons each send exactly one remote Shift+Command+5");
    await p.evaluate(() => {
      for (let i = 1; i <= 80; i++)
        document.querySelector("video").dispatchEvent(new PointerEvent("pointermove", { clientX: i }));
    });
    await p.waitForTimeout(120);
    assert.equal(messages.filter((m) => m.t === "ma").length, 1);
    const steps = await p.evaluate(() => {
      const step = (timeStamp, deltaY, deltaMode = 0) =>
        wheelStep({ timeStamp, deltaY, deltaMode, deltaX: 0 });
      return [
        step(0, 79),
        step(10, 1), // one complete notch
        step(20, 800), // flick limited
        step(60, 1), // no backlog
        step(70, 78),
        step(75, -1), // reversal starts from zero
        step(90, -79),
        step(140, -60),
        step(400, -20), // new gesture
        step(420, -60),
        step(430, 3, 1), // lines
        step(440, -1, 2), // pages
      ];
    });
    assert.deepEqual(steps, [0, -1, 0, 0, 0, 0, 1, 0, 0, 1, -1, 1]);
    await p.evaluate(() => {
      const wheel = (deltaY, extra = {}) =>
        document.querySelector("video").dispatchEvent(
          new WheelEvent("wheel", { clientX: 640, clientY: 360, deltaY, ...extra }),
        );
      wheel(0, { deltaX: 100 });
      wheel(90, { deltaX: 120 });
      wheel(-100, { ctrlKey: true });
      for (let i = 0; i < 80; i++) wheel(1);
      wheel(-120);
      wheel(60);
      window.dispatchEvent(new Event("blur"));
      wheel(20);
    });
    await p.waitForTimeout(150);
    assert.deepEqual(messages.filter((m) => m.w).map((m) => m.w), [-1, 1]);
    console.log("Trackpad distance, flick limit, wheel direction and release passed");
    await require("./images.cjs")(b, p, url, messages);
    await require("./paste.cjs")(p, url, messages, keyboard);
    await require("./clipboard.cjs")(b, p, url, messages);
    // Feed the detector controlled images in Chromium. It must never create
    // any control messages, even when the active desktop geometry changes.
    messages.length = 0;
    const detected = await p.evaluate(() => {
      const video = document.createElement("canvas");
      video.width = video.videoWidth = 1280;
      video.height = video.videoHeight = 720;
      video.readyState = 4;
      const ctx = video.getContext("2d");
      const paint = (x, y, right = x) => {
        ctx.fillStyle = "black";
        ctx.fillRect(0, 0, 1280, 720);
        ctx.fillStyle = "#777";
        ctx.fillRect(x, y, 1280 - x - right, 720 - y * 2);
      };
      const probe = (x, y, right = x) => {
        const tracker = new AutoPointer();
        paint(x, y, right);
        for (let i = 0; i < 5; i++) tracker.frame(video, i * 300);
        return tracker.bounds;
      };
      const borders = probe(5, 0);
      const ambiguous = probe(12, 0, 0);
      const dark = probe(640, 360);
      const letterbox = probe(0, 48);
      const tracker = new AutoPointer();
      let t = 0;
      paint(0, 0);
      for (; t < 1500; t += 300) tracker.frame(video, t);
      // No black bars. The remote arrow moves across a desktop with a
      // four-pixel horizontal and two-pixel vertical scale error.
      for (const pos of [0.1, 0.9, 0.2, 0.8, 0.15, 0.85, 0.3]) {
        const sent = { t: "ma", x: pos, y: pos, b: 0, w: 0 };
        tracker.observe(sent, t, 300);
        paint(0, 0);
        ctx.fillStyle = "#fff";
        const x = Math.round(4 + 1272 * pos),
          y = Math.round(2 + 716 * pos);
        for (let i = 0; i < 18; i++) ctx.fillRect(x, y + i, Math.min(i + 1, 18 - i), 1);
        tracker.frame(video, t + 350);
        t += 500;
      }
      const learned = JSON.parse(JSON.stringify(tracker.bounds));
      tracker.observe({ t: "ma", x: 0.3, y: 0.2, b: 1 }, t, 300);
      paint(80, 0);
      for (let i = 0; i < 6; i++) tracker.frame(video, t + 5000 * (1 + i));
      const dragging = tracker.bounds;
      // Use the measured bounds for the WebSocket coordinate checks below.
      active.pointer.bounds = borders;
      active.pointer.nextProbe = Infinity;
      return { borders, ambiguous, dark, letterbox, learned, dragging };
    });
    assert.equal(detected.borders.x[0] * 1280, 5);
    assert.equal(detected.letterbox.y[0] * 720, 48);
    assert.equal(detected.ambiguous.x, undefined);
    assert.deepEqual(detected.dark, {});
    assert(Math.abs(detected.learned.x[0] * 1280 - 4) <= 1, JSON.stringify(detected));
    assert(Math.abs(detected.learned.y[0] * 720 - 2) <= 1, JSON.stringify(detected));
    assert.deepEqual(detected.dragging, detected.learned);
    assert.equal(messages.filter((m) => m.t === "ma").length, 0);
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
    // A mirrored 1120x720 desktop in a 1280x720 frame on a wide display.
    await p.evaluate(() => {
      window.previousVideo = active.video;
      active.pointer.edges = { x: { base: 80 } };
      active.pointer.bounds = { x: [80 / 1280, 1 - 80 / 1280] };
      sizeDesktop();
    });
    await p.setViewportSize({ width: 1720, height: 840 });
    await checkPoints([
      [0, 420, 0, 0.5],
      [860, 420, 0.5, 0.5],
      [1719, 839, 1, 1],
      [172, 84, 0.1, 0.1],
    ]);
    await p.selectOption("#view", "fit", { force: true });
    await checkPoints([
      [860, 420, 0.5, 0.5],
      [412, 210, 0.5 - 448 / ((1120 * 840) / 720), 0.25],
    ]);
    await p.setViewportSize({ width: 1400, height: 900 });
    await p.waitForFunction(
      () => Math.abs(document.querySelector("video").getBoundingClientRect().width - 1600) < 0.1,
    );
    await checkPoints([
      [140, 90, 0.1, 0.1],
      [1399, 899, 1, 1],
    ]);
    assert(await p.evaluate(() => active.video === window.previousVideo));
    assert.equal(await p.evaluate(() => localStorage.getItem("kvm.view")), "fit");
    await p.selectOption("#view", "original", { force: true });
    await p.evaluate(() => {
      active.pointer.bounds = { x: [5 / 1280, 1 - 5 / 1280] };
    });
    await p.setViewportSize({ width: 1280, height: 720 });
    console.log("Fill, fit, resize and pointer mapping without reconnect passed");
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
    await p.selectOption("#mousemode", "raw", { force: true });
    await checkPoints([
      [0, 400, 0, 0.5],
      [1279, 400, 1, 0.5],
    ]);
    console.log("Automatic cursor alignment, letterboxing, passive motion and unadjusted mode passed");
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
    // Emulate the capability flag from a Pi while CI encodes synthetic frames.
    await context.route("**/api/config", async (route) => {
      const response = await route.fetch();
      if (!response.ok()) return route.fulfill({ response });
      const config = await response.json();
      await route.fulfill({ response, json: { ...config, detailHardware: true } });
    });
    await p.setViewportSize({ width: 1732, height: 1087 });
    await p.reload();
    assert.equal(await p.inputValue("#quality"), "balanced");
    await p.click("#connect");
    await p.waitForFunction(() => active?.pong && document.querySelector("video").videoHeight === 720);
    await p.selectOption("#quality", "auto", { force: true });
    await p.waitForFunction(
      () => active?.rtc && active.pong && document.querySelector("video").videoHeight === 1080,
    );
    await p.reload();
    assert.equal(await p.inputValue("#quality"), "auto");
    await p.click("#connect");
    await p.waitForFunction(
      () => active?.rtc && active.pong && document.querySelector("video").videoHeight === 1080,
    );
    assert.equal(await p.evaluate(() => level), 3);
    console.log("Saved manual quality and automatic 1080p startup passed");
    const q = await context.newPage();
    await q.setViewportSize({ width: 1732, height: 1087 });
    q.on("pageerror", (e) => errors.push(e.message));
    await q.addInitScript(() => {
      RTCPeerConnection.prototype.createOffer = () => Promise.reject(Error("simulate unreachable RTC"));
    });
    await q.goto(url);
    await q.click("#connect");
    await q.waitForFunction(() => document.getElementById("stats").textContent.includes("WebSocket"));
    assert.equal(await q.locator("video").evaluate((v) => v.videoHeight), 720);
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
  .finally(() => {
    server.kill();
    fs.unlinkSync(keyboard);
    fs.rmdirSync(mock);
  });
