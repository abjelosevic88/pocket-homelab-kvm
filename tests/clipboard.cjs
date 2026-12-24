const assert = require("node:assert/strict");

// Two independent browser sessions. The receiver never gets a KVM login.
module.exports = async (b, p, url, messages) => {
  const ctx = await b.newContext();
  const r = await ctx.newPage();
  const errors = [];
  r.on("pageerror", (e) => errors.push(e.message));
  try {
    await r.goto(url + "/receive");
    await r.waitForSelector("#code:not(:empty)");
    await r.waitForFunction(() => document.querySelector("#status").textContent.includes("Clipboard"));
    const code = await r.textContent("#code");
    assert.match(code, /^[A-Z2-7]{4} [A-Z2-7]{4} [A-Z2-7]{4}$/);
    assert.equal((await ctx.request.get(url + "/api/config")).status(), 401);
    assert(await r.isHidden("#outgoing"));
    assert(await r.isDisabled("#sendText"));
    await p.bringToFront();
    await p.context().grantPermissions(["clipboard-read", "clipboard-write"]);
    await p.evaluate(() => navigator.clipboard.writeText("local sentinel"));
    const open = async () => {
      await p.evaluate(() => document.querySelector("#clipboard").click());
      await p.waitForSelector("#clipboardDialog[open]");
    };
    await open();
    await p.fill("#clipCode", code.toLowerCase());
    await p.click("#pairButton");
    await p.waitForFunction(() => document.querySelector("#clipboard").classList.contains("on"));
    await r.waitForSelector("#outgoing");
    messages.length = 0;
    const sample =
      'line 1\nŽivjeli! 👋 Привет\n{"t":"k","a":"d","c":"Enter"} <script>throw Error()</script>\n';
    await r.fill("#outgoing", "🙂".repeat(17000));
    assert(await r.isDisabled("#sendText"));
    await r.fill("#outgoing", sample);
    await r.click("#sendText");
    await p.waitForSelector("#textAlert:not([hidden])");
    assert.equal(await p.evaluate(() => navigator.clipboard.readText()), "local sentinel");
    await p.click("#seeText");
    assert.equal(await p.inputValue("#incoming"), sample);
    await p.click("#copyText");
    await p.waitForFunction(() => document.getElementById("incoming").value === "");
    assert.equal(await p.evaluate(() => navigator.clipboard.readText()), sample);
    assert.equal(messages.filter((m) => m.t === "k" || m.t === "paste").length, 0);
    await r.fill("#outgoing", "second");
    await r.click("#sendText");
    await p.click("#quickCopy");
    await p.waitForSelector("#textAlert[hidden]", { state: "attached" });
    assert.equal(await p.evaluate(() => navigator.clipboard.readText()), "second");
    await open();
    await p.click("#unpairText");
    await r.waitForFunction(() => document.querySelector("#status").textContent.includes("closed"));
    await open();
    await p.fill("#clipCode", code);
    await p.click("#pairButton");
    await p.waitForFunction(() => document.querySelector("#clipStatus").textContent.includes("unavailable"));
    await p.click("#closeClipboard");
    await p.waitForTimeout(80);
    messages.length = 0;
    await p.keyboard.press("Meta+c");
    await p.keyboard.press("Meta+Alt+v");
    await p.waitForTimeout(100);
    assert.deepEqual(
      messages.filter((m) => m.t === "k" && m.a === "d" && m.c.startsWith("Key")).map((m) => m.c),
      ["KeyC", "KeyV"],
    );
    assert.deepEqual(errors, []);
    console.log("Remote copy, remote paste, Unicode clipboard, explicit transfer and unpairing passed");
  } finally {
    await p.context().clearPermissions();
    await ctx.close();
  }
};
