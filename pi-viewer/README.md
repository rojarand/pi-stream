# pi-viewer

Kotlin Multiplatform viewer for the cameras of your machines: sign in, pair machines, see which
are online, and watch the live stream that `pi-streamer` sends from a Raspberry Pi (or another
Linux device) over WebRTC. It runs on **Android**, **iOS** and in the **browser** (Kotlin/Wasm).
Its role in the system is described in `docs/TECHNICAL_SPECIFICATION.md` (section 3.4).

"Camera preview" in this project always means the remote Pi camera stream. The viewer is
receive-only: it never uses the phone's or computer's own camera or microphone.

## Project layout

```text
pi-viewer/
  shared/       KMP library: Compose UI, account API, signaling, state machines, WebRTC abstraction
    commonMain    ui/ (sign-in, machines and watch screens), presentation/ (AppViewModel,
                  LiveConnection, StreamSession), auth/ (AuthManager), api/ (account REST client),
                  signaling/ (v1 protocol + Ktor WebSocket client), webrtc/ (interfaces), platform/
    androidMain   Google libwebrtc (io.github.webrtc-sdk:android), SurfaceViewRenderer
    iosMain       Google libwebrtc (WebRTC.xcframework via Kotlin SwiftPM import), RTCMTLVideoView
    wasmJsMain    browser RTCPeerConnection via JS interop, HTML <video> element
    commonTest    protocol, auth, signaling connection and stream tests (run on every target)
  androidApp/   Android application (MainActivity)
  iosApp/       Xcode project (SwiftUI shell hosting the Compose UI)
  webApp/       Kotlin/Wasm browser application
```

Versions are pinned in `gradle/libs.versions.toml`. The `webrtc` entry pins the Android library and
the iOS Swift package to the same libwebrtc build.

## How it works

1. The user signs in at `pi-account-server` (REST). The session survives app restarts (rotating
   refresh token in the platform settings store).
2. The viewer keeps one WebSocket connection to `pi-signaling-server` (protocol v1): it learns
   which machines are online and reloads the machine list when cameras change. The connection
   reconnects by itself.
3. **Watch** asks the account server for a stream grant for that camera, then sends
   `stream.start`. pi-streamer sends an **offer**; the viewer creates a new peer connection,
   answers, and both sides trickle ICE candidates.
4. Media flows directly from the Pi to the viewer (H.264 Constrained Baseline). The signaling
   server never relays media.

If the stream ends on the machine (for example because too many viewers watch), the viewer shows
the reason.

## Prerequisites

- JDK 17 or newer (Android Studio's bundled JDK works).
- Android Studio with Android SDK 37 (`compileSdk 37.1`).
- Xcode for iOS (tested with Xcode 27.1, iOS deployment target 18.5). The first build downloads `WebRTC.xcframework` (about 2 GB including
  all Apple platforms) through Swift Package Manager.
- Google Chrome (or another browser with WebAssembly GC support) for the web app.
- The services installed on the Pi and the Pi paired with your account (repository `README.md`).

## Open in Android Studio

Open the `pi-viewer` directory. Android Studio picks up the Gradle project and offers the
`androidApp` run configuration. Install the Kotlin Multiplatform plugin to also get iOS run
configurations.

## Configuration

The viewer uses a fixed account server, set at build time by the Gradle property
`pistream.accountServer` in `gradle.properties` (currently RP1, `http://192.168.0.213:8090`). The
build generates it into common code as `ViewerConfig.ACCOUNT_SERVER`. Override it for one build
with `./gradlew ... -Ppistream.accountServer=http://<host>:8090`; for iOS, change
`gradle.properties`, because Xcode runs Gradle itself. The account server hands out the signaling
address and the ICE servers; there are no server or room fields in the app.

ICE servers come with each stream grant (STUN now; TURN once coturn exists). Without TURN the viewer
and the Pi are expected to be on the same LAN.

Platform network settings:

- **Android:** `INTERNET`, `ACCESS_NETWORK_STATE` and `ACCESS_LOCAL_NETWORK`. Android 17 (API 37)
  blocks LAN connections until the user grants local network access ("Nearby devices"), so the app
  asks for it at startup. Plain `ws://` is allowed only in debug builds
  (`androidApp/src/debug/res/xml/network_security_config.xml`).
- **iOS:** `NSLocalNetworkUsageDescription` in `iosApp/iosApp/Info.plist`. iOS shows the local
  network prompt on first use on a real device. Plain `ws://` to IP addresses needs no App
  Transport Security exception.
- **Browser:** nothing to grant. Plain HTTP is fine on the LAN; the viewer uses no capture APIs.

## Run

Install the services on the Pi and pair it with your account first (repository `README.md`,
"Quick start"):

```sh
./scripts/install-services.sh
```

### Android

```sh
./gradlew :androidApp:installDebug
```

Or run `androidApp` from Android Studio. Allow local network access when asked, sign in and tap **Watch**.

### iOS (Simulator)

Open `iosApp/iosApp.xcodeproj` in Xcode and run the `iosApp` scheme on a simulator, or from the
command line:

```sh
cd iosApp
xcodebuild -project iosApp.xcodeproj -scheme iosApp -configuration Debug \
  -destination 'platform=iOS Simulator,name=iPhone 17e' -derivedDataPath build/dd build
xcrun simctl install booted build/dd/Build/Products/Debug-iphonesimulator/PiViewer.app
xcrun simctl launch booted org.finanteq.multiplatform.iosApp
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

Open <http://localhost:8081>. Serving the web viewer from the dev server is the interim way to run
it; its deployment is decided later. `./gradlew :webApp:wasmJsBrowserDistribution` builds the
static files into `webApp/build/dist/wasmJs/productionExecutable`.

## Test

```sh
./gradlew :shared:allTests            # Android host, iOS simulator and wasmJs (headless Chrome)
./gradlew :androidApp:assembleDebug :webApp:wasmJsBrowserDistribution
```

The end-to-end checks used during development (real Pi, real camera; details in the repository's
`AGENTS.md`):

- **Browser:** Playwright with Google Chrome. Compose draws on a canvas: click at the bounding box
  center of the accessibility node, wait about 0.4 s after focusing a field and type with a small
  delay, otherwise keystrokes are lost. Poll `getVideoPlaybackQuality()` on the `<video>` element:
  `totalVideoFrames` should grow by about 30 per second.
- **Android emulator:** tap with `adb shell input tap`, type with `adb shell input text`, submit
  the password with `KEYCODE_ENTER`, and read the stats line ("638 × 480 · 30 fps · 0 packets
  lost") with `adb exec-out uiautomator dump /dev/tty`.
- **iOS Simulator:** [AXe](https://github.com/cameroncooke/AXe) (`axe tap -x -y`, `axe type`,
  `axe describe-ui`), screenshots with `xcrun simctl io <udid> screenshot`. The app's bundle ID is
  `org.finanteq.multiplatform.iosApp`.

Check sign-in, watch, stop, watch again, a pi-streamer restart (machine offline, then online), a
signaling server restart (automatic reconnect), a second viewer at the same time, and (browser) a
page reload.

## Known limitations

See `docs/TECHNICAL_SPECIFICATION.md` section 15. In short: no HTTPS/TURN yet (LAN only), the
refresh token is in the plain platform settings store, real-device testing on iOS has not been
done (simulator only), and the Android emulator decodes at 20-26 fps.
