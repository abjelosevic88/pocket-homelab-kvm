"use strict";
const statusText = document.getElementById("status");
const code = document.getElementById("code");
const copy = document.getElementById("copy");
const canvas = document.getElementById("received");
const outgoing = document.getElementById("outgoing");
const sendText = document.getElementById("sendText");
const another = document.getElementById("another");
const changeMode = document.getElementById("switchMode");
const privacy = document.getElementById("privacy");
const imageHint = privacy.textContent;
let textMode = false,
  paired = false;
const endpoint = (location.protocol === "https:" ? "wss://" : "ws://") + location.host + "/ws/receive";
let socket, image, expiry;
function clearImage() {
  clearTimeout(expiry);
  image = null;
  copy.hidden = true;
  canvas.hidden = true;
  canvas.width = canvas.height = 0;
}
function reset() {
  socket?.close();
  socket = null;
  code.textContent = "";
  clearImage();
  outgoing.value = "";
  outgoing.readOnly = false;
  paired = false;
  another.textContent = "New code";
  updateText();
}
function receive() {
  reset();
  if (textMode) return startText();
  if (!navigator.clipboard?.write || !window.ClipboardItem) {
    statusText.textContent = "Use a browser with image clipboard support over HTTPS.";
    return;
  }
  statusText.textContent = "Getting a one-time code…";
  const ws = (socket = new WebSocket(endpoint));
  let received = false;
  ws.onclose = () => {
    if (socket !== ws || received) return;
    code.textContent = "";
    statusText.textContent = "Code expired or connection closed. Get a new code when ready.";
  };
  ws.onmessage = async ({ data }) => {
    if (socket !== ws || received) return;
    if (typeof data === "string") {
      code.textContent = data.match(/.{4}/g).join(" ");
      statusText.textContent = "Enter this code in the viewer’s Images panel within two minutes.";
      return;
    }
    received = true;
    code.textContent = "";
    statusText.textContent = "Preparing image…";
    const png = new Blob([data], { type: "image/png" });
    let bmp;
    try {
      bmp = await createImageBitmap(png);
      if (socket !== ws) return;
      const scale = Math.min(1, 400 / bmp.width, 200 / bmp.height);
      canvas.width = Math.max(1, Math.round(bmp.width * scale));
      canvas.height = Math.max(1, Math.round(bmp.height * scale));
      canvas.getContext("2d").drawImage(bmp, 0, 0, canvas.width, canvas.height);
      canvas.hidden = false;
      image = png;
      copy.hidden = false;
      statusText.textContent =
        "Review the image, then click Copy image to replace this computer’s clipboard.";
      expiry = setTimeout(() => {
        clearImage();
        statusText.textContent = "Preview expired. Request another image.";
      }, 120000);
    } catch {
      if (socket === ws) statusText.textContent = "Invalid image. Try a new code.";
    } finally {
      bmp?.close();
    }
  };
}
copy.onclick = async () => {
  const png = image;
  if (!png) return;
  try {
    await navigator.clipboard.write([new ClipboardItem({ "image/png": png })]);
    if (image !== png) return;
    clearImage();
    statusText.textContent =
      "Image copied. Focus your chat and use ⌥⌘V through Pocket KVM or paste directly on this computer.";
  } catch {
    if (image === png)
      statusText.textContent = "Clipboard access failed. Allow image copying in this browser and try again.";
  }
};
function updateText() {
  const bytes = new TextEncoder().encode(outgoing.value).length;
  const tooLong = bytes > 65536;
  sendText.disabled = !paired || !bytes || tooLong || outgoing.readOnly;
  document.getElementById("size").textContent = tooLong ? "Shorten the text to 64 KiB or less." : "";
}
function startText() {
  statusText.textContent = "Getting a text pairing code…";
  const ws = (socket = new WebSocket(endpoint, "kvm-text-v1"));
  ws.onmessage = ({ data }) => {
    if (socket !== ws) return;
    const m = JSON.parse(data);
    if (m.t === "clipCode") {
      code.textContent = m.text.match(/.{4}/g).join(" ");
      statusText.textContent = "In the viewer, open Clipboard and enter this code within two minutes.";
    } else if (m.t === "clipPaired") {
      paired = true;
      code.textContent = "";
      another.textContent = "Unpair";
      statusText.textContent = "Paired. Review your text before sending.";
      outgoing.focus();
    } else if (m.t === "clipSent") {
      outgoing.value = "";
      outgoing.readOnly = false;
      statusText.textContent = "Sent. Choose Copy to this Mac in the viewer.";
    }
    updateText();
  };
  ws.onclose = () => {
    if (socket !== ws) return;
    reset();
    statusText.textContent = "Text connection closed. Get a new code to pair again.";
  };
}
outgoing.oninput = updateText;
sendText.onclick = () => {
  if (sendText.disabled || socket?.readyState !== WebSocket.OPEN) return;
  outgoing.readOnly = true;
  updateText();
  socket.send(outgoing.value);
  statusText.textContent = "Sending…";
};
changeMode.onclick = () => {
  textMode = !textMode;
  document.getElementById("heading").textContent = textMode ? "Share text" : "Receive an image";
  changeMode.textContent = textMode ? "Receive image" : "Send text";
  document.getElementById("textPanel").hidden = sendText.hidden = !textMode;
  privacy.textContent = textMode
    ? "Only send text you’re allowed to share. This tab never reads the clipboard automatically. Pairing lasts up to 15 minutes."
    : imageHint;
  receive();
};
another.onclick = () => {
  if (!paired) return receive();
  reset();
  statusText.textContent = "Unpaired. Get a new code to pair again.";
};
window.addEventListener("pagehide", reset);
window.addEventListener("pageshow", (e) => {
  if (e.persisted) receive();
});
receive();
