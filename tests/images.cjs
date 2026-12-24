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
    for (const [id, keys] of [
      ["captureArea", ["ControlLeft", "ShiftLeft", "MetaLeft", "Digit4"]],
      ["captureScreen", ["ControlLeft", "ShiftLeft", "MetaLeft", "Digit3"]],
      ["pasteRemote", ["MetaLeft", "KeyV"]],
    ]) {
      await open();
      assert.equal(await p.inputValue("#imageCode"), "");
      assert.equal(await p.isVisible("#preview"), false);
      messages.length = 0;
      await p.click("#" + id);
      await p.waitForTimeout(100);
      assert.deepEqual(
        messages.filter((m) => m.t === "k").map((m) => m.c),
        keys,
      );
      assert.equal(messages.filter((m) => m.t !== "ping").at(-1).t, "kr");
    }
    assert.deepEqual(errors, []);
    console.log("Isolated image transfer, full-size clipboard and remote Mac shortcuts passed");
  } finally {
    await receiver.close();
  }
};
