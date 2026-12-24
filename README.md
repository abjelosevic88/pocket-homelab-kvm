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

## Why WebRTC

- **H.264, hardware-encoded.** The Pi 4's encoder (`h264_v4l2m2m`) produces a smooth,
  low-latency stream that holds up over a LAN or a tailnet — far lighter than MJPEG.
- **One connection.** Video down, input up, no polling.
- **Installable.** Add it to your home screen; fullscreen captures almost every
  keyboard shortcut via the Keyboard Lock API (needs HTTPS — see below).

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

## Dependencies

- Go 1.26+ (to build).
- `ffmpeg` on the target, with an H.264 encoder (`h264_v4l2m2m` on the Pi, or
  `libx264`).

## Build and run

```sh
go build -o pocket-kvm .
# cross-build for the Pi:
GOOS=linux GOARCH=arm64 go build -o pocket-kvm .

./pocket-kvm
# -> Pocket KVM on http://localhost:8080/?key=<generated>
```

It binds to loopback by default and prints a URL with a random access key. Open that
URL; the key is remembered in a cookie.

### Options

| Flag | Env | Default | Meaning |
|---|---|---|---|
| `-addr` | `KVM_ADDR` | `127.0.0.1:8080` | Listen address. Use a tailnet address to expose it on your tailnet. |
| `-key` | `KVM_KEY` | random | Access key appended as `?key=…`. |
| `-video` | `KVM_VIDEO` | `/dev/video0` | V4L2 capture device. |
| `-width` / `-height` / `-fps` | `KVM_WIDTH` … | `1920` / `1080` / `30` | Capture geometry. |
| `-bitrate` | `KVM_BITRATE` | `6M` | H.264 bitrate. |
| `-input-format` | `KVM_INPUT_FORMAT` | (auto) | V4L2 pixel format, e.g. `uyvy422`, `mjpeg`. |
| `-encoder` | `KVM_ENCODER` | `h264_v4l2m2m` | ffmpeg H.264 encoder (`libx264` as a fallback). |
| `-ffmpeg` | `KVM_FFMPEG` | `ffmpeg` | ffmpeg binary. |
| `-hid-keyboard` | `KVM_HID_KEYBOARD` | `/dev/hidg0` | Keyboard gadget (empty to disable). |
| `-hid-mouse` | `KVM_HID_MOUSE` | `/dev/hidg1` | Absolute pointer gadget (empty to disable). |
| `-hid-mouse-rel` | `KVM_HID_MOUSE_REL` | — | Relative mouse gadget (optional). |
| `-stun` | `KVM_STUN` | — | STUN server; not needed on a LAN/tailnet. |

## Over Tailscale

Keep `-addr` on loopback or a tailnet address — never expose it to the open internet.
To get HTTPS (which the Keyboard Lock API and installed-PWA fullscreen want), put it
behind `tailscale serve`:

```sh
tailscale serve --bg 8080
```

Then open the `https://<machine>.<tailnet>.ts.net/` URL. Keyboard Lock, which captures
Cmd/Ctrl-Tab, Esc, the function keys and so on, only works over HTTPS and while the
page is fullscreen.

## Security

- Loopback by default; you choose when to expose it.
- Every request needs the access key (checked in constant time); the key is stripped
  from the URL into a cookie on first load.
- Non-GET requests are same-origin only.

This is a homelab tool. Anyone who can reach it and has the key controls the target's
keyboard and mouse — treat the key like a password and keep the service on your
tailnet.

## License

MIT © Aleksandar Bjelosevic
