"use strict";

// Let the browser deliver the user's paste gesture. No background clipboard
// reads, permission prompts, or shared clipboard history.
const pasteDialog = $("pasteDialog"),
  review = $("pasteReview");
let pasteJob,
  pasteTimer,
  pasteSeq = 0;
function pasteNotice(message, sticky = false) {
  clearTimeout(pasteTimer);
  const el = $("pasteStatus");
  el.textContent = message;
  el.hidden = !message;
  if (!sticky)
    pasteTimer = setTimeout(() => {
      el.hidden = true;
    }, 3500);
}

function cancelPaste() {
  if (pasteDialog.open) pasteDialog.close();
  review.value = "";
  if (!pasteJob) return;
  clearTimeout(pasteJob.timer);
  pasteJob = null;
  pasteNotice("Paste stopped. Check the field before retrying.");
}

function pasteKey(e) {
  if (pasteJob) {
    e.preventDefault();
    if (e.type === "keydown" && e.code === "Escape") release();
    return true;
  }
  const localModifier = e.metaKey || (e.ctrlKey && !/Mac|iPhone|iPad/.test(navigator.platform));
  if (e.code !== "KeyV" || !localModifier || e.shiftKey) return false;
  if (e.type === "keyup" || e.repeat) {
    e.preventDefault();
    return true;
  }
  // Release the forwarded modifier before typing any clipboard characters.
  release();
  if (e.altKey) {
    e.preventDefault();
    macShortcut("MetaLeft", "KeyV");
  }
  return true;
}

function pasteReady() {
  return (
    active?.pong &&
    !active.waiting &&
    !document.hidden &&
    document.hasFocus() &&
    active.input?.readyState === WebSocket.OPEN &&
    performance.now() - active.last <= 1100
  );
}

function nextPasteChunk() {
  const job = pasteJob;
  if (job.owner !== active || !pasteReady()) return release();
  if (job.offset === job.text.length) {
    pasteJob = null;
    pasteNotice("Text typed · " + job.offset + " characters");
    return;
  }
  job.seq = ++pasteSeq;
  const text = job.text.slice(job.offset, job.offset + 12);
  send({ t: "paste", seq: job.seq, text, breaks: job.breaks });
  job.offset += text.length;
  job.timer = setTimeout(release, 3000);
  pasteNotice("Pasting " + job.offset + " / " + job.text.length + " · Esc to stop", true);
}

function pasted(ack) {
  if (!pasteJob || pasteJob.seq !== ack.seq) return;
  clearTimeout(pasteJob.timer);
  if (!ack.ok) {
    release();
    pasteNotice("USB typing failed. Check the remote keyboard.");
    return;
  }
  nextPasteChunk();
}

function typePaste(text, breaks = false) {
  release();
  if (!pasteReady() || !text) return;
  pasteJob = { text, breaks, owner: active, offset: 0 };
  nextPasteChunk();
}

function checkReview() {
  const value = review.value;
  const unsupported = /[^\x20-\x7e\n]/.test(value);
  const multiline = value.includes("\n");
  $("pasteHint").textContent = unsupported
    ? "This USB keyboard supports printable US characters. Edit unsupported characters before pasting."
    : multiline
      ? "One line replaces line breaks with spaces. Only use Shift+Enter in apps where it inserts a new line. Some apps may submit text."
      : "Review the text before typing it on the remote computer.";
  $("pasteLines").hidden = !multiline;
  $("pasteLine").textContent = multiline ? "Paste as one line" : "Paste text";
  $("pasteLine").disabled = $("pasteLines").disabled = !value || unsupported;
}
review.oninput = checkReview;
$("cancelPaste").onclick = cancelPaste;
pasteDialog.addEventListener("close", () => {
  review.value = "";
});
$("pasteLine").onclick = () => typePaste(review.value.replace(/\n/g, " "));
$("pasteLines").onclick = () => typePaste(review.value, true);

document.addEventListener("paste", (e) => {
  if (
    !e.isTrusted ||
    !active?.pong ||
    document.querySelector("dialog[open]") ||
    e.target.closest?.("input,textarea,button,select,[contenteditable]")
  )
    return;
  e.preventDefault();
  if (pasteJob || !pasteReady()) return;
  release();
  const data = e.clipboardData;
  if (data.files.length) {
    const image = Array.from(data.files).find((f) => f.type.startsWith("image/"));
    if (image) localImages.preview(image);
    else pasteNotice("Paste a PNG, JPEG, WebP or plain text.");
    return;
  }
  const text = data.getData("text/plain").replace(/\r\n?/g, "\n").replace(/\t/g, "    ");
  if (!text) return pasteNotice("No plain text to paste.");
  if (/^[\x20-\x7e]+$/.test(text)) return typePaste(text);
  review.value = text;
  checkReview();
  pasteDialog.showModal();
});
