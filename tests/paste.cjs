const assert = require("node:assert/strict");
const fs = require("node:fs");

module.exports = async (p, url, messages, keyboard) => {
  await p.context().grantPermissions(["clipboard-write"], { origin: url });
  await p.bringToFront();
  const start = fs.statSync(keyboard).size;
  const local = async (text) => {
    messages.length = 0;
    await p.evaluate((t) => navigator.clipboard.writeText(t), text);
    await p.keyboard.press("Control+v");
  };
  const done = () =>
    p.waitForFunction(
      () => !pasteJob && document.querySelector("#pasteStatus").textContent.startsWith("Text typed"),
      null,
      { timeout: 4000 },
    );
  const chunks = () =>
    messages
      .filter((m) => m.t === "paste")
      .map((m) => m.text)
      .join("");
  await local("Hi! repeated 123 $@#");
  await done();
  assert.equal(chunks(), "Hi! repeated 123 $@#");
  const data = fs.readFileSync(keyboard).subarray(start);
  const keys = [];
  for (let i = 0; i < data.length; i += 8) if (data[i + 2]) keys.push([data[i], data[i + 2]]);
  assert.equal(keys.length, 20);
  assert.deepEqual(keys.slice(0, 3), [
    [2, 11],
    [0, 12],
    [2, 30],
  ]);
  assert(!keys.some(([mods, key]) => mods & 9 || key === 40));
  // On Linux CI, explicitly supply the browser editing command associated
  // with Command+V on macOS. The page must allow the native paste event.
  messages.length = 0;
  await p.evaluate(() => navigator.clipboard.writeText("From local Mac"));
  const cdp = await p.context().newCDPSession(p);
  await p.keyboard.down("Meta");
  await cdp.send("Input.dispatchKeyEvent", {
    type: "rawKeyDown",
    modifiers: 4,
    key: "v",
    code: "KeyV",
    windowsVirtualKeyCode: 86,
    commands: ["Paste"],
  });
  await p.keyboard.up("Meta");
  await cdp.detach();
  await p.waitForFunction(
    () => document.querySelector("#pasteStatus").textContent === "Text typed · 14 characters",
    null,
    { timeout: 4000 },
  );
  assert.equal(chunks(), "From local Mac");
  assert(!messages.some((m) => m.t === "k" && m.c === "KeyV"));
  await local("one\r\ntwo\n");
  await p.waitForSelector("#pasteDialog[open]");
  assert.equal(chunks(), "");
  await p.click("#pasteLine");
  await done();
  assert.equal(chunks(), "one two ");
  await local("hello\nworld");
  await p.click("#pasteLines");
  await done();
  assert.equal(chunks(), "hello\nworld");
  assert(messages.find((m) => m.t === "paste").breaks);
  await local("hello\u2603");
  assert(await p.isDisabled("#pasteLine"));
  await p.click("#cancelPaste");
  assert.equal(chunks(), "");
  await local("a".repeat(500));
  await p.keyboard.press("Escape");
  await p.waitForTimeout(400);
  assert(chunks().length > 0 && chunks().length < 500);
  assert.equal(await p.evaluate(() => pasteJob), null);
  messages.length = 0;
  const offset = fs.statSync(keyboard).size;
  await p.keyboard.press("Meta+Alt+v");
  await p.waitForTimeout(150);
  assert.equal(messages.filter((m) => m.t === "macShortcut" && m.a === "paste").length, 1);
  const reports = fs.readFileSync(keyboard).subarray(offset);
  const pressed = [];
  for (let i=0; i<reports.length; i+=8) {
    if (reports[i+2]) pressed.push([reports[i], reports[i+2]]);
  }
  assert.deepEqual(pressed, [[8, 25]]);
  assert.deepEqual(reports.subarray(-8), Buffer.alloc(8));
  assert.equal(chunks(), "");
  await p.context().clearPermissions();
  console.log("Local clipboard paste, USB reports, multiline review, cancellation and remote paste passed");
};
