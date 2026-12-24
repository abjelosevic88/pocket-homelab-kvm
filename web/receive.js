"use strict";
const $ = (id) => document.getElementById(id);
const statusText = $("status"), code = $("code"), copy = $("copy"), canvas = $("received");
const outgoing = $("outgoing"), sendText = $("sendText"), another = $("another");
const endpoint = (location.protocol === "https:" ? "wss://" : "ws://") + location.host + "/ws/receive";
let socket, paired = false;
const queue = [];

function reset() {
  socket?.close();
  socket = null;
  paired = false;
  code.textContent = outgoing.value = "";
  outgoing.readOnly = false;
  another.textContent = "New code";
  $("textPanel").hidden = true;
  for (const item of queue) clearTimeout(item.expiry);
  queue.length = 0;
  showFirst();
  updateText();
}
function count() {
  $("count").textContent = queue.length + " of 5 waiting · Each image expires after two minutes.";
}
function remove(item) {
  const index = queue.indexOf(item);
  if (index < 0) return;
  clearTimeout(item.expiry);
  queue.splice(index, 1);
  if (socket?.readyState === WebSocket.OPEN) socket.send(JSON.stringify({ t: "imageDone" }));
  if (!index) showFirst();
  else count();
}
async function showFirst() {
  const item = queue[0];
  $("imagePanel").hidden = !item;
  canvas.hidden = copy.hidden = true;
  canvas.width = canvas.height = 0;
  count();
  if (!item) return;
  let bmp;
  try {
    bmp = await createImageBitmap(item.png);
    if (queue[0] !== item) return;
    const scale = Math.min(1, 400 / bmp.width, 200 / bmp.height);
    canvas.width = Math.max(1, Math.round(bmp.width * scale));
    canvas.height = Math.max(1, Math.round(bmp.height * scale));
    canvas.getContext("2d").drawImage(bmp, 0, 0, canvas.width, canvas.height);
    canvas.hidden = copy.hidden = false;
    copy.disabled = false;
  } catch {
    if (queue[0] !== item) return;
    statusText.textContent = "Unreadable image skipped.";
    remove(item);
  } finally {
    bmp?.close();
  }
}
function enqueue(data) {
  const item = { png: new Blob([data], { type: "image/png" }) };
  item.expiry = setTimeout(() => {
    statusText.textContent = "An image expired. Pairing is still active.";
    remove(item);
  }, 120000);
  queue.push(item);
  count();
  if (queue.length === 1) {
    statusText.textContent = "Review the image, then copy it to this Mac.";
    showFirst();
  }
}
$("discard").onclick = () => {
  if (!queue.length) return;
  remove(queue[0]);
  statusText.textContent = "Image discarded.";
};
copy.onclick = async () => {
  const item = queue[0];
  if (!item) return;
  copy.disabled = true;
  try {
    await navigator.clipboard.write([new ClipboardItem({ "image/png": item.png })]);
    if (queue[0] !== item) return;
    remove(item);
    statusText.textContent = "Image copied. Paste with ⌥⌘V through KVM before copying the next one.";
  } catch {
    if (queue[0] !== item) return;
    copy.disabled = false;
    statusText.textContent = "Allow image copying in this browser and try again.";
  }
};
function updateText() {
  const bytes = new TextEncoder().encode(outgoing.value).length;
  const tooLong = bytes > 65536;
  sendText.disabled = !paired || !bytes || tooLong || outgoing.readOnly;
  $("size").textContent = tooLong ? "Shorten the text to 64 KiB or less." : "";
}
function receive() {
  reset();
  statusText.textContent = "Getting a pairing code…";
  const ws = (socket = new WebSocket(endpoint, "kvm-clipboard-v1"));
  ws.onmessage = ({ data }) => {
    if (socket !== ws) return;
    if (typeof data !== "string") return enqueue(data);
    const m = JSON.parse(data);
    if (m.t === "clipCode") {
      code.textContent = m.text.match(/.{4}/g).join(" ");
      statusText.textContent = "Enter this code once in Images or Clipboard within two minutes.";
    } else if (m.t === "clipPaired") {
      paired = true;
      code.textContent = "";
      another.textContent = "Unpair";
      $("textPanel").hidden = false;
      statusText.textContent = "Paired. Receive images or send text without another code.";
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
    statusText.textContent = "Connection closed. Get a new code to pair again.";
  };
}
outgoing.oninput = updateText;
sendText.onclick = () => {
  if (sendText.disabled || socket?.readyState !== WebSocket.OPEN) return;
  outgoing.readOnly = true;
  updateText();
  socket.send(JSON.stringify({ t: "clipText", text: outgoing.value }));
  statusText.textContent = "Sending…";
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
