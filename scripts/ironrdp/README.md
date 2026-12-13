# OpsHub IronRDP browser fixes

The checked-in npm archive in `web/third-party/` is based on
`@devolutions/iron-remote-desktop-rdp` 0.7.0, release commit
`e45f68c7e52297ca50d33b44c0ace36c9940fbe6` from
<https://github.com/Devolutions/IronRDP>.

`performance-flags.patch` adds a protocol-specific `performanceFlags(number)`
extension. The WASM session builder validates and forwards it into
`connector::Config.performance_flags`, which upstream serializes into the
Client Info PDU (`TS_EXTENDED_INFO_PACKET.performanceFlags`). The existing
authentication, credentials, transport and graphics codecs are
unchanged. The extension is applied before connecting, including on reconnect.

The server selects a preset, returned as `performanceFlags` in the connection
response. The UI adapter adds it alongside the display-control extension:

- Low bandwidth: `0x00af` disables wallpaper, full-window drag, menu animations,
  theming and cursor shadows; font smoothing remains enabled.
- High quality: `0x0180` enables font smoothing and requests desktop composition;
  no disable flags are set. Windows policy still determines available effects.
- Both presets share viewport sizing (up to 2560×1440). Recording settings only
  control browser capture/upload and are separate from RDP performance flags.

No Windows Agent update or persistent wallpaper/registry change is involved.
Removing wallpaper requests a solid background, not a particular RGB color.
Older theme/composition flags may be ignored on modern Windows.

`web/e2e/desktop-performance-wire.mock.spec.ts` loads the actual packaged WASM,
negotiates with a local mock RDP peer and decodes `performanceFlags` from the
outbound Client Info PDU for both presets. It stops before desktop activation;
the fake credentials and test certificate are never used outside that fixture.
`desktop-display.mock.spec.ts` separately covers equal resolution, fitted page,
input coordinates, fullscreen and recording finalization before reconnect.

## Confirmed desktop sizing (`0.7.0-opshub.2`)

The same patch fixes upstream's discarded `canvasResizedCallback` and stale
`Session.desktopSize()`. On Deactivate All, the old canvas stays intact until
reactivation finishes. Canvas, softbuffer and decoded image then adopt the
server-confirmed size together before notifying JavaScript. This also handles
server-initiated resizes and dimensions different from the client's request.

The OpsHub adapter fits the actual canvas uniformly inside its container and
centers it. It sends resize through `Session.resize()` rather than the UI SDK's
`ui.resize()`, which changes CSS before the server responds. The page debounces
viewport changes for 300 ms, permits one outstanding resize and coalesces later
changes. Only a server acknowledgement updates the displayed resolution. After
8 seconds without confirmation, it retains the last confirmed frame with a
notice; no automatic reconnect or further requests are sent while that request
is outstanding. A late response resumes adaptation. Hidden containers are ignored.

The wire fixture also completes real WASM activation/reactivation, holds the
final acknowledgement, checks canvas/session/callback dimensions and paints the
new bottom-right pixel to verify decoded image and renderer stride. The browser
fixture delays responses, checks aspect ratio and centering while dragging,
coalescing, input coordinates, and decoding the finalized recording. These are
local fixtures; actual Windows acceptance remains a deployment check.

## Rebuild

Prerequisites: Git, Python 3, Node/npm, Rust 1.89.0 with the
`wasm32-unknown-unknown` target, and wasm-pack 0.13.1. The upstream Cargo and npm
lockfiles are used unchanged. Run from the repository:

```sh
bash scripts/ironrdp/build-rdp-package.sh
cd web
npm install --ignore-scripts --no-audit --no-fund
```

`IRONRDP_SOURCE_DIR` can select an existing checkout at the exact pinned commit.
The script applies only the included patch, builds the WASM module and wrapper,
and packages upstream licenses and build provenance. App builds need only
`npm ci`; Docker copies `web/third-party` before that step. Updating the archive
requires updating its integrity in `web/package-lock.json`.

Sources:
- <https://learn.microsoft.com/en-us/windows/win32/termserv/imsrdpclientadvancedsettings-performanceflags>
- <https://github.com/Devolutions/IronRDP/blob/e45f68c7e52297ca50d33b44c0ace36c9940fbe6/crates/ironrdp-connector/src/connection.rs>
