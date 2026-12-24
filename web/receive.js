"use strict";
const statusText = document.getElementById("status");
const code = document.getElementById("code");
const copy = document.getElementById("copy");
const canvas = document.getElementById("received");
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
}
function receive() {
  reset();
  if (!navigator.clipboard?.write || !window.ClipboardItem) {
    statusText.textContent = "Use a browser with image clipboard support over HTTPS.";
    return;
  }
  statusText.textContent = "Getting a one-time code…";
  const ws = (socket = new WebSocket(
    (location.protocol === "https:" ? "wss://" : "ws://") + location.host + "/ws/receive",
  ));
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
    statusText.textContent = "Image copied. Focus your chat and use ⌥⌘V through Pocket KVM or paste directly on this computer.";
  } catch {
    if (image === png)
      statusText.textContent = "Clipboard access failed. Allow image copying in this browser and try again.";
  }
};
document.getElementById("another").onclick = receive;
window.addEventListener("pagehide", reset);
window.addEventListener("pageshow", (e) => {
  if (e.persisted) receive();
});
receive();
