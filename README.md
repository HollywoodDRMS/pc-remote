# PC Remote

See and control a Windows PC from an iPhone, over a private link.

- `host/` is the Windows app (Go). It records the screen with ffmpeg and moves the mouse and keyboard.
- `ios/` is the iPhone app (SwiftUI).
- `host/cmd/link/` packs the private tunnel ([tsnet](https://tailscale.com/kb/1244/tsnet)) into the iPhone app, so the Tailscale app isn't needed.

Downloads are on the Releases page. GitHub builds and tests both apps on every change.

## How it stays private

- The PC only listens inside your own Tailscale network. No port is opened on your router or Wi-Fi.
- Only devices signed in to the same account are answered.
- Each phone is paired once with a code that works one time and lasts three minutes.
- After pairing, the phone checks the PC's identity and the PC checks the phone's on every connection. The shared secret is never sent again.
- Files are limited to Downloads, Desktop, Documents, Pictures and Videos.
