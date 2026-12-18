# pi-viewer

Kotlin Multiplatform viewer for the live camera stream that `pi-streamer` publishes from a
Raspberry Pi (or another Linux device) over WebRTC. It runs on **Android**, **iOS** and in the
**browser** (Kotlin/Wasm).

"Camera preview" in this project always means the remote Pi camera stream. The viewer is
receive-only: it never uses the phone's or computer's own camera or microphone.

## Project layout

```text
pi-viewer/
  shared/       KMP library: Compose UI, signaling, connection state machine, WebRTC abstraction
    commonMain    ui/ (App, ViewerScreen), presentation/ (ViewerController, ViewerViewModel),
                  signaling/ (protocol + Ktor WebSocket client), webrtc/ (interfaces), platform/
    androidMain   Google libwebrtc (io.github.webrtc-sdk:android), SurfaceViewRenderer
    iosMain       Google libwebrtc (WebRTC.xcframework via Kotlin SwiftPM import), RTCMTLVideoView
    wasmJsMain    browser RTCPeerConnection via JS interop, HTML <video> element
    commonTest    protocol and controller tests (run on every target)
  androidApp/   Android application (MainActivity)
  iosApp/       Xcode project (SwiftUI shell hosting the Compose UI)
  webApp/       Kotlin/Wasm browser application
```

Versions are pinned in `gradle/libs.versions.toml`. The `webrtc` entry pins the Android library and
the iOS Swift package to the same libwebrtc build.

## How it works

1. The viewer opens `ws://<server>/join?room=<room>` on `pi-signaling-server`.
2. The server tells pi-streamer that a peer joined, and pi-streamer sends an **offer**.
3. The viewer creates a **new** peer connection for every offer, answers, and trickles ICE
   candidates both ways.
4. Media flows directly from the Pi to the viewer (H.264 Constrained Baseline). The signaling
   server never relays media.

If the media connection fails, pi-streamer sends a new offer and the viewer reconnects by itself.
If the signaling connection is lost, the viewer shows the error. Tap Connect to try again.

## Prerequisites

- JDK 17 or newer (Android Studio's bundled JDK works).
- Android Studio with Android SDK 37 (`compileSdk 37.1`).
- Xcode for iOS (tested with Xcode 27.1, iOS deployment target 18.5). The first build downloads `WebRTC.xcframework` (about 2 GB including
  all Apple platforms) through Swift Package Manager.
- Google Chrome (or another browser with WebAssembly GC support) for the web app.
- A running `pi-signaling-server` and `pi-streamer` (see the repository's `AGENTS.md` runbook).

## Open in Android Studio

Open the `pi-viewer` directory. Android Studio picks up the Gradle project and offers the
`androidApp` run configuration. Install the Kotlin Multiplatform plugin to also get iOS run
configurations.

## Configuration

The server URL and room are entered in the app and remembered for the next launch. The server field
accepts `host:port`, `ws://host:port` or `wss://host:port`. The app adds `/join?room=<room>`.

| Target | Default server | Notes |
| --- | --- | --- |
| Android emulator | `ws://10.0.2.2:8080` | `10.0.2.2` is the host machine as seen from the emulator. |
| Android device | enter `ws://<computer-LAN-IP>:8080` | Same LAN as the Pi. |
| iOS Simulator | `ws://localhost:8080` | The simulator shares the Mac's network. |
| iOS device | enter `ws://<computer-LAN-IP>:8080` | Needs `TEAM_ID` (see below). |
| Browser | `ws://<page host>:8080` | Uses the host that served the page. |

ICE uses the Google STUN server (`stun:stun.l.google.com:19302`), like pi-streamer. There is no
TURN server: the viewer and the Pi are expected to be on the same LAN.

Platform network settings:

- **Android:** `INTERNET`, `ACCESS_NETWORK_STATE` and `ACCESS_LOCAL_NETWORK`. Android 17 (API 37)
  blocks LAN connections until the user grants local network access ("Nearby devices"), so the app
  asks for it when you tap Connect. Plain `ws://` is allowed only in debug builds
  (`androidApp/src/debug/res/xml/network_security_config.xml`).
- **iOS:** `NSLocalNetworkUsageDescription` in `iosApp/iosApp/Info.plist`. iOS shows the local
  network prompt on first use on a real device. Plain `ws://` to IP addresses needs no App
  Transport Security exception.
- **Browser:** nothing to grant. The page is served over plain HTTP from the dev server, which is
  fine for `localhost` and LAN testing.

## Run

Start the signaling server and the streamer first (from the repository root):

```sh
cd pi-signaling-server && make build && ./pi-signaling-server -addr :8080
# on the Pi: ./pi-streamer -signal-addr "ws://<computer-LAN-IP>:8080/join?room=default"
```

### Android

```sh
./gradlew :androidApp:installDebug
```

Or run `androidApp` from Android Studio. Tap **Connect**, then allow local network access.

### iOS (Simulator)

Open `iosApp/iosApp.xcodeproj` in Xcode and run the `iosApp` scheme on a simulator, or from the
command line:

```sh
cd iosApp
xcodebuild -project iosApp.xcodeproj -scheme iosApp -configuration Debug \
  -destination 'platform=iOS Simulator,name=iPhone 17e' -derivedDataPath build/dd build
xcrun simctl install booted build/dd/Build/Products/Debug-iphonesimulator/PiViewer.app
xcrun simctl launch booted com.pistream.viewer
```

The Xcode build phase "Compile Kotlin Framework" runs
`./gradlew :shared:embedAndSignAppleFrameworkForXcode`. WebRTC reaches the app through the
`KotlinMultiplatformLinkedPackage` local Swift package, which the Kotlin Gradle plugin generates and
keeps up to date. If a build stops with "Synthetic linkage package files changed during the
build", the package was just regenerated (for example after a WebRTC version change): build again.

For a real device, set `TEAM_ID` in `iosApp/Configuration/Config.xcconfig` to your Apple
Development Team ID.

### Browser (Kotlin/Wasm)

```sh
./gradlew :webApp:wasmJsBrowserDevelopmentRun
```

Open <http://localhost:8081>. The dev server uses port 8081 because the signaling server uses 8080.
For a static build, run `./gradlew :webApp:wasmJsBrowserDistribution` and serve
`webApp/build/dist/wasmJs/productionExecutable`.

## Test

```sh
./gradlew :shared:allTests            # Android host, iOS simulator and wasmJs (headless Chrome)
./gradlew :androidApp:assembleDebug :webApp:wasmJsBrowserDistribution
```

The end-to-end checks used during development (real Pi, real camera):

- **Browser:** Playwright with Google Chrome. Click Connect at the button's screen position (the
  Compose canvas covers the accessibility nodes) and poll `getVideoPlaybackQuality()` on the
  `<video>` element: `totalVideoFrames` should grow by about 30 per second.
- **Android emulator:** tap with `adb shell input tap`, read the stats line ("638 × 480 · 30 fps ·
  0 packets lost") with `adb exec-out uiautomator dump /dev/tty`.
- **iOS Simulator:** [AXe](https://github.com/cameroncooke/AXe) (`axe tap --label Connect --udid
  <udid>`, `axe describe-ui --udid <udid>`), screenshots with `xcrun simctl io <udid> screenshot`.

Check connect, disconnect, reconnect, a pi-streamer restart, rotation and (browser) a page reload.

## Known limitations

- One viewer per room. pi-signaling-server broadcasts every message to the whole room, so a second
  viewer also answers pi-streamer's offers and the two viewers take the stream from each other.
- No automatic reconnect after the signaling connection is lost. Tap Connect.
- Real-device testing on iOS has not been done yet (simulator only).
