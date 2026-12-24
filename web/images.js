"use strict";
const localImages = (() => {
  const pick = $("imageFile"),
    code = $("imageCode");
  const preview = $("preview"),
    submit = $("sendImage"),
    note = $("imageNote");
  const hint = note.textContent;
  const maxBytes = 12 * 1024 * 1024;
  let image,
    request,
    generation = 0;
  $("receiverAddress").textContent = location.host + "/receive";
  const token = () => code.value.replace(/[\s-]/g, "").toUpperCase();
  function update() {
    const paired = !!remoteText.imageKey;
    code.hidden = $("imageSetup").hidden = paired;
    $("imagePaired").hidden = !paired;
    if (paired) code.value = "";
    submit.disabled = !!request || !image || (!paired && !/^[A-Z2-7]{12}$/.test(token()));
    for (const el of [code, $("chooseImage"), $("captureArea"), $("captureScreen"), $("recordScreen"), $("saveArea"), $("pasteRemote")])
      el.disabled = !!request;
  }
  function clear() {
    generation++;
    image = null;
    pick.value = "";
    preview.hidden = true;
    preview.width = preview.height = 0;
    update();
  }
  window.addEventListener("pairchange", () => {
    update();
    if (!request) note.textContent = remoteText.imageKey ? "Ready for multiple images." : hint;
  });
  imageDialog.addEventListener("close", () => {
    if (imageDialog.open) return;
    request?.abort();
    request = null;
    code.value = "";
    note.textContent = remoteText.imageKey ? "Paste the next image. No code needed." : hint;
    clear();
  });
  async function load(file) {
    if (request || !imageDialog.open) return;
    clear();
    const id = generation;
    if (!file || !["image/png", "image/jpeg", "image/webp"].includes(file.type))
      return (note.textContent = "Choose a PNG, JPEG or WebP image.");
    if (file.size > maxBytes) return (note.textContent = "Choose an image up to 12 MiB.");
    note.textContent = "Preparing preview…";
    let bmp;
    try {
      bmp = await createImageBitmap(file);
      if (id !== generation) return;
      const { width, height } = bmp;
      if (width > 8192 || height > 8192 || width * height > 20000000)
        return (note.textContent = "Choose a smaller image (up to 20 megapixels and 8192 pixels per side).");
      const scale = Math.min(1, 360 / width, 120 / height);
      preview.width = Math.max(1, Math.round(width * scale));
      preview.height = Math.max(1, Math.round(height * scale));
      preview.getContext("2d").drawImage(bmp, 0, 0, preview.width, preview.height);
      preview.hidden = false;
      // Send only pixels, never the file name, EXIF or unrelated clipboard formats.
      const canvas = document.createElement("canvas");
      canvas.width = width;
      canvas.height = height;
      canvas.getContext("2d").drawImage(bmp, 0, 0);
      const png = await new Promise((resolve) => canvas.toBlob(resolve, "image/png"));
      canvas.width = 0;
      if (id !== generation) return;
      if (!png || png.size > maxBytes)
        return (note.textContent = "The PNG exceeds 12 MiB. Try a smaller selection.");
      image = png;
      note.textContent = width + " × " + height + " · Ready to send.";
      update();
    } catch {
      if (id === generation) note.textContent = "Could not read this image.";
    } finally {
      bmp?.close();
    }
  }
  $("chooseImage").onclick = () => pick.click();
  pick.onchange = () => load(pick.files[0]);
  code.oninput = update;
  imageDialog.addEventListener("paste", (e) => {
    const file = Array.from(e.clipboardData.files).find((f) => f.type.startsWith("image/"));
    if (!file && e.target === code) return;
    e.preventDefault();
    load(file);
  });
  imageDialog.addEventListener("dragover", (e) => e.preventDefault());
  imageDialog.addEventListener("drop", (e) => {
    e.preventDefault();
    load(e.dataTransfer.files[0]);
  });
  submit.onclick = async () => {
    if (submit.disabled || !active?.pong || active.waiting) return;
    const task = (request = new AbortController());
    update();
    note.textContent = "Sending image…";
    try {
      if (!remoteText.imageKey) {
        note.textContent = "Pairing…";
        const ok = await remoteText.pair(token());
        if (request !== task) return;
        if (!ok) {
          note.textContent = "Pairing failed. Check the code and live connection.";
          return;
        }
      }
      const res = await fetch("/api/image", {
        method: "POST",
        body: image,
        signal: task.signal,
        headers: { "Content-Type": "image/png", "X-KVM-Pair": remoteText.imageKey, "X-KVM-Viewer": viewer },
      });
      if (request !== task) return;
      code.value = "";
      if (res.ok) {
        clear();
        note.textContent =
          "Sent. Paste another image here, or use Copy image on the remote Mac and ⌥⌘V in chat.";
      } else {
        note.textContent =
          res.status === 409
            ? "Queue full. Copy or discard an image on the remote Mac, then retry."
            : res.status === 410
              ? "Pairing ended. Check the receiver and get a new code."
              : "Transfer failed. Check the connection and image size.";
      }
    } catch {
      if (request === task)
        note.textContent = "Transfer interrupted. Check the receiver before sending again.";
    } finally {
      if (request === task) {
        request = null;
        update();
      }
    }
  };
  return {
    preview(file) {
      $("images").click();
      load(file);
    },
  };
})();
