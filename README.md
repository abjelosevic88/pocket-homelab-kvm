<div align="center">

<img src="web/icons/icon.svg" width="96" height="96" alt="Pocket KVM">

# Pocket KVM

**A browser KVM for a Raspberry Pi: low-latency H.264 video over WebRTC, with keyboard and mouse. Installs nothing on the target.**

[![CI](https://github.com/abjelosevic88/pocket-homelab-kvm/actions/workflows/ci.yml/badge.svg)](https://github.com/abjelosevic88/pocket-homelab-kvm/actions/workflows/ci.yml)
[![License: MIT](https://img.shields.io/badge/License-MIT-blue.svg)](LICENSE)

</div>

Pocket KVM turns a Raspberry Pi (or any Linux box with a V4L2 HDMI-capture device
and a USB HID gadget) into a KVM you reach from a browser. It streams the target's
screen as H.264 over WebRTC and forwards your keyboard and mouse back over USB — so
the target machine only ever sees a monitor and a keyboard. Nothing is installed on
it, no agent runs on it, and it needs no network of its own.

One Go binary, the web UI embedded, installable as a PWA on your phone.

## Playback

Start with **Auto video** and **Auto quality**. WebRTC sends H.264 directly to the
browser when ICE succeeds, along with direct WebRTC DataChannels for mouse moves
(unordered UDP) and keyboard/clicks. If negotiation or presentation fails, the
browser tries fragmented MP4 over the same HTTPS endpoint. Clipboard pairing and
fallback input use a separate WebSocket. The server only opens the capture device
while streaming or taking a snapshot. Opening a new viewer replaces the old controller.

| Quality | Default size | Frames/s | Target rate |
|---|---|---:|---:|
| Detail | 1920×1080 | 30 (up to 50 on V4L2) | 10 Mb/s (live 2–14 Mb/s on V4L2) |
| Balanced | 1280×720 | 30 | 2.5 Mb/s |
| Remote | 1280×720 | 24 | 1.5 Mb/s |
| Saver | 960×540 | 15 | 0.85 Mb/s |

Auto starts at 1080p on landscape displays larger than 720p in physical pixels
when the Pi hardware encoder and browser support Full HD WebRTC. Otherwise it
starts at Balanced. Persistent loss, low displayed frame rate, delayed input
or repeated buffer jumps reduce quality. A sustained healthy connection can raise it.
The browser remembers your quality selection across reloads. Select **Auto quality**
to resume adaptation after choosing a fixed profile.
A quality change restarts the encoder briefly. Detail uses WebRTC when the
browser confirms H.264 constrained baseline level 4.0 decoding at 1080p30.
Lower profiles use level 3.1. Select **1080p · Detail** and **Auto video** to
prefer Full HD and retain the WebSocket fallback.

On a Raspberry Pi exposing the bcm2835 hardware encoder at /dev/video11, the
default Detail WebRTC path streams directly from V4L2 capture into the hardware
encoder using zero-copy DMABUF buffers — with no FFmpeg subprocess, High profile
negotiation, instant PLI keyframe recovery, and live bitrate adaptation without
restarting the stream. The status bar shows **WebRTC · V4L2** when this path is
active. Lower profiles and the WebSocket fallback continue to use FFmpeg.
If the encoder or media connection fails, Auto video falls back to WebSocket.
Keep KVM_ENCODER at libx264 for an independent software fallback.

Move the pointer near the top edge to see transport, rendered fps, video bitrate
and input round-trip time. Video timing shows a browser estimate when available,
or the local MP4 buffer depth. Neither measures the full click-to-screen delay.
Fullscreen keyboard capture depends on browser support and permission.

### KVM controls

Click the sliders button on the right to show or hide the toolbar. Drag the
button up or down if it covers a control.
It opens below the remote menu bar. Clicking the desktop dismisses the toolbar
and sends that same click to the remote computer.

### Display size

**Fill window** fills the available space in landscape. It may stretch the
desktop when the window has different proportions. **Fit desktop** keeps the
original proportions and is the default in portrait. Both modes automatically
remove detected black margins around a mirrored display. **Original frame**
shows the entire HDMI signal, including any margins. The browser remembers your
selection. Switching views leaves the stream and capture resolution unchanged.

### Pointer alignment

**Mouse: auto** is the default. It accounts for the displayed video rectangle,
checks for consistent black margins inside the captured picture and refines scale
from ordinary cursor movements across the screen. No setup clicks or generated
pointer movements are required. Analysis runs in the viewing browser. Sampled
pixels are held temporarily in memory and never sent back to the server.

An obscured cursor, busy background or low contrast may prevent a reliable
measurement. The last confident mapping stays in effect for the current stream.
**Mouse: unadjusted** uses only the video rectangle.

Two-finger scrolling accumulates 80 pixels of vertical movement per USB wheel
step. Fast flicks send at most one step every 50 ms without queuing extra
steps. Changing direction or pausing for over 200 ms clears partial movement.
Horizontal swipes and trackpad pinch gestures send no wheel steps.

### Paste text from your clipboard

Focus a field on the remote computer, then press **⌘V** in the viewer
(**Ctrl+V** on Windows or Linux). The browser handles the paste gesture and
the Pi types the plain text over USB. The remote clipboard stays unchanged.
No receiver page is needed. Use **⌥⌘V** or **Images → Paste remote clipboard**
to paste the remote Mac's own clipboard.

The target needs a US keyboard layout with Caps Lock off. The viewer sends
printable ASCII and expands tabs to four spaces. For other characters you
can edit the text before sending. For multiple lines, choose one line or
use Shift+Enter only where that shortcut inserts a line break. Some apps
submit text on Shift+Enter. Press **Esc** to stop a long paste. Losing focus,
disconnecting or clicking the remote screen also stops further chunks.
Up to 12 characters already on the way can still arrive.

### Copy text from the remote Mac

With the remote desktop focused, **⌘C** copies on the remote Mac. Use
**⌥⌘V** to paste there. To bring selected text to your local clipboard,
use a receiver page the remote Mac is permitted to access over HTTPS.

1. Open `/receive` on the remote Mac. Skip pairing if you already paired for images.
2. In the viewer, open **Clipboard**, enter the code and click **Pair**.
3. Copy the desired text on the remote Mac. In the receiver text box, use
   **⌥⌘V** through the viewer or **⌘V** directly on the remote Mac.
4. Review the text and choose **Send to viewer**. In the viewer, choose
   **Copy to this Mac** and paste into your local app with **⌘V**.

A one-time code expires after two minutes. Images and text share one pairing.
Pairing requires an authenticated
active viewer and lasts up to 15 minutes. Closing the tab, disconnecting
the viewer or choosing **Unpair** ends the pairing. Each transfer is limited
to 64 KiB of UTF-8 plain text. The viewer holds only the latest preview and
clears it after two minutes. Only share text you are allowed to transfer.
Neither page monitors the system clipboard. Copying to the local clipboard
may also add the text to your clipboard history.

### Record the remote Mac’s screen

In **Images → Capture on the remote Mac**, click **Record screen**.
The toolbar’s **Record** button does the same thing. Use either button
without pressing any keys on the viewing computer. On the remote Mac,
choose **Record Entire Screen** or **Record Selected Portion**. In
**Options**, choose a local folder on that Mac, then click **Record** in
the macOS toolbar. Use the Stop button in the Mac’s menu bar to finish.
Disconnecting the viewer does not stop a recording started by macOS.

The KVM button only sends the keyboard shortcut. The Pi and the viewing
browser do not save or transfer the recording. To reuse the video on the
remote Mac, select the saved file in Finder and press **⌘C**. Focus an
app that accepts video files and press **⌥⌘V** through the viewer, or use
the app’s file picker.

### Pasting images

Open **Images** on the viewer toolbar. For a screenshot of the remote Mac,
choose **Select area** and drag on the remote desktop, or choose **Copy full
screen**. Click the destination field on the remote Mac and choose **Paste
on Mac** or press **⌥⌘V**. The button disappears after 45 seconds. You can
also use **Images → Paste remote clipboard**. This sends ⌘V for whatever
is currently on that Mac's clipboard. Check the attachment before submitting.

The Pi confirms when it has sent the shortcut over USB. It cannot read the
remote clipboard or tell if the destination accepted an image. If the app
ignores the paste, use **Images → Save area as file**, drag a selection,
then attach the saved screenshot with the app's file picker. The destination
and shortcuts depend on the remote Mac's screenshot settings.

To send an existing local image, both browsers need permitted access to the
same KVM service over HTTPS. Keep the receiver on the private network.

1. On the destination computer, open `/receive` on the KVM site in a browser.
   This page displays a one-time code and needs no KVM sign-in.
2. Paste an image with **⌘V** in the connected viewer or open **Images** to
   drop or choose a file. Check the preview and click **Send image**. Enter
   the code before the first send unless you paired for text already.
3. On the destination, check the preview and click **Copy image**. Focus the
   desired chat box and press ⌥⌘V in the viewer.

Keep the receiver tab open. You can close and reopen **Images** and send more
pictures without another code. The receiver queues up to five images in order.
Copy and paste each one before copying the next, or discard it. When the queue
fills, the viewer keeps the unsent preview for retry while the panel is open.
Each queued image expires after two minutes. Only an authenticated active
viewer can send. The receiver has no control privileges. Images are relayed
in memory. Input and converted PNG are each limited to 12 MiB,
20 megapixels and 8192 pixels per side. The receiver needs an image-capable
browser clipboard. Closing the preview does not erase the system clipboard or
its history. HDMI and keyboard/mouse alone cannot transfer a local image.

## Hardware

- A Raspberry Pi 4 (or similar Linux SBC).
- An HDMI → CSI/USB capture device exposed as `/dev/video0` (V4L2).
- A USB gadget connection to the target (the Pi's USB-C port in peripheral mode),
  presenting a keyboard and pointer.

## USB HID gadget

Pocket KVM writes HID reports to `/dev/hidgN` character devices. Create these with a
configfs USB gadget before starting the server. The report descriptors it expects:

| Device | Default path | Report |
|---|---|---|
| Keyboard | `/dev/hidg0` | 8-byte boot keyboard: `[modifiers, 0, k1..k6]` |
| Absolute pointer | `/dev/hidg1` | 6-byte: `[buttons, x_lo, x_hi, y_lo, y_hi, wheel]`, X/Y logical range `0..32767` |
| Relative mouse (optional) | — | 4-byte: `[buttons, dx, dy, wheel]` |

The absolute pointer is what makes the mouse track your cursor 1:1 inside the video.
A relative mouse is optional, for pointer-lock mode. There are several good guides to
building a composite HID gadget on the Pi (the PiKVM and `usb_gadget` configfs docs
are a solid reference); any gadget matching the descriptors above will work.

## Build and run

Build with Go 1.26.5 or later. Install FFmpeg with libx264 on the capture host.
Grant the service user access to the camera and HID devices.

```sh
go build -o pocket-kvm .
# Alternatively cross-build for a 64-bit Raspberry Pi
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -o pocket-kvm .
```

On the capture host, create a key once under the service account.

```sh
umask 077
mkdir -p ~/.config/pocket-kvm
test -e ~/.config/pocket-kvm/key || openssl rand -hex 32 > ~/.config/pocket-kvm/key
./pocket-kvm
```

Open http://127.0.0.1:8080 using a local browser or SSH tunnel and paste the
key in the password field. The server issues a signed, HttpOnly session cookie
valid for 30 days. Sign out to clear the local cookie. Rotate the key and restart
the service to invalidate sessions on all devices. Keep secrets out of URLs.

## HTTPS and Tailscale

The service accepts local HTTP only by default. For a separate HTTPS reverse proxy,
set the listener and the trusted upstream peer under the service account.
Use your proxy's IP and the browser-facing hostname in place of these examples.

```sh
export KVM_ADDR="<capture-host-tailnet-ip>:8080"
export KVM_PROXY="<proxy-tailnet-ip> kvm.example.org"
./pocket-kvm
```

The proxy setting can also be stored as one line in
`~/.config/pocket-kvm/proxy`. It pins the connecting peer IP, Host and
`X-Forwarded-Proto: https`. Keep Host and Origin intact, overwrite forwarded
protocol headers and forward WebSocket upgrades. Use an encrypted private
connection between the proxy and the capture host.

Restrict access with tailnet grants. Allow the proxy TCP 8080 to the KVM,
trusted viewers TCP 443 to the proxy and optionally UDP 51000–51019 to the
KVM for WebRTC. No public port forwarding or external ICE service is needed.
When the proxy shares port 443 with other apps, keep application login enabled.
Check direct versus relayed connectivity separately for the proxy and the KVM.

## Settings

Run `./pocket-kvm -help` for flags. The environment variables below set defaults.

| Variable | Default |
|---|---|
| KVM_ADDR | 127.0.0.1:8080 |
| KVM_KEY_FILE | $XDG_CONFIG_HOME/pocket-kvm/key or ~/.config/pocket-kvm/key |
| KVM_KEY | Overrides the private file when set. Use a random key of at least 32 characters. |
| KVM_PROXY | Optional trusted IP and hostname separated by a space |
| KVM_VIDEO / KVM_INPUT_FORMAT | /dev/video0 / uyvy422 |
| KVM_WIDTH / KVM_HEIGHT / KVM_FPS / KVM_BITRATE | Balanced profile, 1280 / 720 / 30 / 2500k |
| KVM_FFMPEG / KVM_ENCODER | ffmpeg / libx264 |
| KVM_DETAIL_ENCODER | auto (detect Pi hardware, otherwise use KVM_ENCODER), libx264 or h264_v4l2m2m |
| KVM_V4L2_ENCODER | auto (zero-copy /dev/video11 on Pi), off, or explicit V4L2 M2M device path |
| KVM_HID_KEYBOARD / KVM_HID_MOUSE | /dev/hidg0 / /dev/hidg1 |
| KVM_HID_MOUSE_REL | Disabled by default |

## Tests

```sh
go test -race ./...
go vet ./...
go build -o pocket-kvm .
# With Python 3, FFmpeg, Playwright and its Chromium installed
node tests/browser.cjs
```

The browser test starts a loopback instance with synthetic video and HID disabled.
It verifies playback beyond a buffer trim, recovery from a stalled stream, viewer
takeover, WebRTC fallback, motion coalescing, adaptive quality and sign-out.

## License

MIT © Aleksandar Bjelosevic
