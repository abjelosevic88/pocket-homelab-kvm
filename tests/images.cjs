const assert = require("node:assert/strict");

module.exports = async (browser, p, url, messages) => {
  const receiver = await browser.newContext({ permissions: ["clipboard-read", "clipboard-write"] });
  const r = await receiver.newPage();
  const errors = [];
  r.on("pageerror", (e) => errors.push(e.message));
  try {
    await r.goto(url + "/receive");
    await r.waitForFunction(() => document.querySelector("#code").textContent.length > 0);
    const token = await r.textContent("#code");
    assert.match(token, /^[A-Z2-7]{4} [A-Z2-7]{4} [A-Z2-7]{4}$/);
    assert.equal((await receiver.request.get(url + "/api/config")).status(), 401);
    const open = async () => {
      await p.bringToFront();
      await p.evaluate(() => document.querySelector("#images").click());
      await p.waitForSelector("#imageDialog[open]");
    };
    await open();
    messages.length = 0;
    await p.fill("#imageCode", token);
    // Exercise a real paste gesture with a multi-megabyte synthetic screenshot.
    await p.context().grantPermissions(["clipboard-write"], { origin: url });
    await p.evaluate(async () => {
      const c = document.createElement("canvas");
      c.width = 3492;
      c.height = 2366;
      const ctx = c.getContext("2d");
      ctx.fillStyle = "#238ace";
      ctx.fillRect(0, 0, c.width, c.height);
      const pixels = ctx.createImageData(c.width, 400);
      for (let i = 0; i < pixels.data.length; i++)
        pixels.data[i] = i % 4 === 3 ? 255 : Math.floor(Math.random() * 256);
      ctx.putImageData(pixels, 0, 0);
      const blob = await new Promise((resolve) => c.toBlob(resolve));
      await navigator.clipboard.write([new ClipboardItem({ "image/png": blob })]);
    });
    await p.keyboard.press("Control+v");
    await p.context().clearPermissions();
    await p.waitForSelector("#preview:not([hidden])");
    await p.waitForFunction(() => !document.querySelector("#sendImage").disabled);
    assert.equal(await r.isVisible("#copy"), false);
    await p.click("#sendImage");
    await p.waitForFunction(() => document.querySelector("#imageNote").textContent.startsWith("Sent."));
    await r.bringToFront();
    await r.waitForSelector("#copy:not([hidden])");
    await r.click("#copy");
    await r.waitForFunction(() => document.querySelector("#status").textContent.startsWith("Image copied"));
    const size = await r.evaluate(async () => {
      const [item] = await navigator.clipboard.read();
      const bmp = await createImageBitmap(await item.getType("image/png"));
      return [bmp.width, bmp.height];
    });
    assert.deepEqual(size, [3492, 2366]);
    await p.bringToFront();
    assert.equal(messages.filter((m) => m.t === "k").length, 0);
    await p.click("#closeImages");
    // A paste on the desktop opens a preview. Pairing survives closing the panel.
    await p.waitForFunction(() => document.activeElement === document.body);
    await p.keyboard.press("Control+v");
    await p.waitForSelector("#imageDialog[open]");
    await p.waitForFunction(() => !document.querySelector("#sendImage").disabled);
    assert(await p.isHidden("#imageCode"));
    assert(await p.isVisible("#imagePaired"));
    await p.click("#sendImage");
    await r.waitForSelector("#copy:not([hidden])");
    await p.waitForFunction(() => document.querySelector("#imageNote").textContent.startsWith("Sent."));
    const make = async (width) => {
      const png = await p.evaluate(async (width) => {
        const canvas = document.createElement("canvas");
        canvas.width = width;
        canvas.height = 16;
        return canvas.toDataURL().split(",")[1];
      }, width);
      await p.setInputFiles("#imageFile", { name: "demo.png", mimeType: "image/png", buffer: Buffer.from(png, "base64") });
      await p.waitForFunction(() => !document.querySelector("#sendImage").disabled);
      await p.click("#sendImage");
      await p.waitForFunction(() => /^(Sent|Queue)/.test(document.querySelector("#imageNote").textContent));
    };
    for (let width = 20; width <= 24; width++) await make(width);
    assert.match(await p.textContent("#imageNote"), /^Queue full/);
    await r.waitForFunction(() => document.querySelector("#count").textContent.startsWith("5 of 5"));
    assert.equal(await r.locator("#received").evaluate((c) => c.width), Math.round((200 * 3492) / 2366));
    await r.click("#discard");
    await r.waitForFunction(() => document.querySelector("#received").width === 20);
    await p.click("#sendImage");
    await p.waitForFunction(() => document.querySelector("#imageNote").textContent.startsWith("Sent."));
    for (let width = 20; width <= 24; width++) {
      await r.waitForFunction((w) => document.querySelector("#received").width === w, width);
      await r.click("#discard");
    }
    await r.fill("#outgoing", "paired for both");
    await r.click("#sendText");
    await p.waitForFunction(() => document.querySelector("#incoming").value === "paired for both");
    await p.click("#closeImages");
    await p.click("#dismissText");
    await open();
    await p.click("#unpairImages");
    await p.waitForSelector("#imageCode");
    await p.click("#closeImages");
    console.log("One pairing across images and text, queue limit, retry, FIFO and unpair passed");
    for (const [id, action] of [
      ["captureArea", "area"],
      ["captureScreen", "screen"],
      ["saveArea", "saveArea"],
      ["pasteRemote", "paste"],
    ]) {
      await open();
      assert.equal(await p.inputValue("#imageCode"), "");
      assert.equal(await p.isVisible("#preview"), false);
      messages.length = 0;
      await p.click("#" + id);
      await p.waitForFunction(() => !active.shortcut);
      const shortcuts = () => messages.filter((m) => m.t === "macShortcut").map((m) => m.a);
      assert.deepEqual(shortcuts(), [action]);
      assert(!messages.some((m) => m.t === "k" || m.t === "paste"));
      if (action === "area") {
        assert(await p.isHidden("#captureActions"));
        await p.mouse.move(110, 150);
        await p.mouse.down();
        await p.mouse.move(490, 350);
        await p.mouse.up();
        await p.waitForSelector("#pasteCapture");
        await p.mouse.click(300, 440);
        assert.deepEqual(shortcuts(), ["area"]);
        await p.click("#pasteCapture");
        await p.waitForFunction(() => document.querySelector("#pasteStatus").textContent.startsWith("⌘V sent"));
        assert.deepEqual(shortcuts(), ["area","paste"]);
        assert(await p.isHidden("#captureActions"));
      } else if (action === "screen") {
        await p.click("#dismissCapture");
        assert.deepEqual(shortcuts(), ["screen"]);
      } else {
        assert(await p.isHidden("#captureActions"));
      }
    }
    assert.deepEqual(errors, []);
    console.log("Isolated image transfer, full-size clipboard and remote Mac shortcuts passed");
  } finally {
    await receiver.close();
  }
};
