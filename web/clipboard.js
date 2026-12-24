"use strict";

const remoteText = (() => {
  const dialog = $("clipboardDialog"),
    status = $("clipStatus"),
    incoming = $("incoming");
  const code = $("clipCode"),
    button = $("clipboard");
  const hint = "Paired. Close this panel and use ⌥⌘V in the remote text box, then choose Send to viewer.";
  const token = () => code.value.replace(/[\s-]/g, "").toUpperCase();
  let paired = false,
    pending,
    imageKey = "",
    expiry,
    revision = 0;
  function render() {
    $("clipSetup").hidden = paired;
    $("unpairText").hidden = !paired;
    $("clipPreview").hidden = !incoming.value;
    $("textAlert").hidden = !incoming.value || dialog.open;
    $("pairButton").disabled = pending || !/^[A-Z2-7]{12}$/.test(token());
    button.classList.toggle("on", paired);
  }
  function discard() {
    revision++;
    clearTimeout(expiry);
    incoming.value = "";
    status.textContent = paired ? hint : "";
    render();
  }
  function disconnect() {
    paired = false;
    imageKey = "";
    finishPair(false);
    code.value = "";
    discard();
    dialog.close();
  }
  function open() {
    release();
    if (document.pointerLockElement) document.exitPointerLock();
    dialog.showModal();
    render();
    if (!paired) code.focus();
  }
  function finishPair(ok) {
    pending?.(ok);
    pending = null;
    window.dispatchEvent(new Event("pairchange"));
  }
  function pair(token) {
    if (pending || paired || !pasteReady()) return Promise.resolve(false);
    return new Promise((resolve) => {
      pending = resolve;
      render();
      send({ t: "clipPair", text: token });
    });
  }
  function message(m) {
    if (m.t === "clipInvalid") {
      status.textContent = "Code unavailable. Check the pairing code or get a new one.";
      finishPair(false);
    } else if (m.t === "clipPaired") {
      paired = true;
      imageKey = m.text;
      finishPair(true);
      code.value = "";
      status.textContent = hint;
      if (dialog.open) {
        dialog.close();
        pasteNotice("Paired for images and text. Use ⌥⌘V in the remote text box.");
      }
    } else if (m.t === "clipClosed") {
      paired = false;
      imageKey = "";
      finishPair(false);
      discard();
      status.textContent = "Unpaired. Get a new code to reconnect.";
    } else if (m.t === "clipText" && paired) {
      discard();
      incoming.value = m.text;
      status.textContent = "Review before copying. This preview clears after two minutes.";
      expiry = setTimeout(discard, 120000);
    }
    render();
  }
  async function copy() {
    if (!incoming.value) return;
    const before = revision;
    try {
      await navigator.clipboard.writeText(incoming.value);
      if (before !== revision) return;
      discard();
      dialog.close();
      pasteNotice("Copied to this Mac. Use ⌘V in a local app.");
    } catch {
      if (before !== revision) return;
      if (!dialog.open) open();
      incoming.select();
      status.textContent = "Press ⌘C to copy the selected text locally.";
    }
  }
  code.oninput = render;
  $("pairText").onsubmit = (e) => {
    e.preventDefault();
    if ($("pairButton").disabled) return;
    if (!pasteReady()) {
      status.textContent = "Wait for live video, then try again.";
      return;
    }
    status.textContent = "Pairing…";
    pair(token());
  };
  $("unpairImages").onclick = $("unpairText").onclick = () => {
    if (!pasteReady()) {
      status.textContent = "Disconnect the viewer to end this pairing.";
      return;
    }
    send({ t: "clipStop" });
    disconnect();
  };
  $("closeClipboard").onclick = () => dialog.close();
  dialog.onclose = () => {
    if (dialog.open) return;
    code.value = "";
    button.blur();
    bar.classList.remove("show");
    render();
  };
  $("textAlert").onpointerdown = release;
  $("seeText").onclick = button.onclick = open;
  $("clearText").onclick = $("dismissText").onclick = discard;
  $("copyText").onclick = $("quickCopy").onclick = copy;
  return { message, disconnect, pair, get imageKey() { return imageKey; } };
})();
