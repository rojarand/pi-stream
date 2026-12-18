# AGENT.md

# pi-stream — Agent Instructions

## 1. Project Overview

pi-stream is an evolving, multi-application project for capturing, transporting and presenting real-time audio and video.

The project is intended to support devices such as Raspberry Pi and other Linux-based systems as streaming sources, with remote clients on mobile and web platforms.

The architecture must remain flexible. Technologies, libraries, protocols and implementation details may change when there is a clear technical reason. Existing implementations are a starting point, not permanent architectural constraints.

The long-term objective is a lightweight, reliable, extensible and platform-independent streaming ecosystem.

## 2. Applications

The project consists of three applications.

### `pi-signaling-server`

A Go application responsible for WebSocket-based signaling and connection coordination.

Responsibilities:
- Accept WebSocket connections.
- Manage signaling rooms.
- Relay WebRTC SDP offers and answers.
- Relay ICE candidates.
- Handle client disconnections and room cleanup.

The signaling server coordinates WebRTC connection establishment. It must not relay the actual audio or video media.

### `pi-streamer`

A Go application responsible for capturing and publishing media from Linux devices.

Current implementation:
- Linux camera capture using V4L2.
- H.264 video capture/encoding using available camera hardware.
- WebRTC publishing using Pion.
- WebSocket communication with `pi-signaling-server`.
- SDP and ICE negotiation.
- RTCP feedback handling, including keyframe requests and retransmission support.

Preserve working functionality. Do not replace the existing implementation without a demonstrated technical reason.

Audio is a future capability. It is not required in the current MVP.

### `pi-viewer`

A Kotlin Multiplatform application for receiving and presenting streams.

"Camera preview" and "live video" in this document always mean the **remote live stream from the Linux device's camera** (for example the Raspberry Pi camera), received over WebRTC from `pi-streamer`. The viewer never uses the phone's or computer's own camera or microphone, never captures or sends local media, and must not request camera or microphone permissions.

Required targets:
- Android.
- iOS.
- WebAssembly (`wasmJs`) running in a browser.

All three targets are required in the single MVP milestone.

The application should share as much business logic, networking, state management and UI code as practical.

Platform-specific implementations are expected where required by native WebRTC APIs, browser APIs, video rendering or operating-system integration.

## 3. The Single Milestone

There is exactly **one milestone** for the current development scope.

### Milestone: End-to-end cross-platform video streaming MVP

Deliver a working end-to-end system in which:

1. `pi-signaling-server` runs and accepts WebSocket connections.
2. `pi-streamer` captures live video from a Linux camera and publishes it using WebRTC.
3. `pi-viewer` connects to the signaling server from Android.
4. `pi-viewer` connects to the signaling server from iOS.
5. `pi-viewer` runs in a browser as a Kotlin/Wasm application.
6. Each viewer joins the configured signaling room.
7. WebRTC SDP and ICE negotiation completes.
8. Each viewer receives and displays the live video from the Linux device's camera (receive-only, never the viewer device's own camera).
9. Users can disconnect cleanly and reconnect.
10. Connection failures and relevant errors are visible.

All three viewer targets must be built and validated. A successful Android implementation alone does not complete the milestone.

The initial integration test should use one streamer and one viewer at a time, preferably on the same local network.

Do not create additional milestones or turn implementation tasks into separate milestones. You may organize the work into tasks and technical checkpoints, but they all belong to this single milestone.

## 4. MVP Scope

### Included

- One Linux streaming device.
- One active viewer at a time.
- Live video only, received from the Linux device's camera. The viewer is receive-only.
- Android application.
- iOS application.
- Browser application compiled to WebAssembly.
- WebSocket signaling.
- WebRTC media transport.
- H.264 video playback.
- Basic connection status and error handling.
- Manual configuration of signaling server URL and room name.
- Clean connection and disconnection lifecycle.

### Explicitly excluded

Do not implement these features in the current milestone:

- Audio capture or playback.
- Capturing, previewing or sending the viewer device's own camera or microphone.
- Multiple simultaneous viewers.
- Multiple stream management.
- User accounts.
- Authentication or authorization.
- Application-level access control.
- Stream discovery.
- Recording or media storage.
- Cloud infrastructure.
- Production deployment automation.
- TURN server deployment.
- Advanced monitoring or analytics.
- Background streaming guarantees.
- Complex settings or administration screens.

These may be considered in future project evolution.

### Security clarification

No additional application-level security is required for this MVP. Server addresses, ports and room names may be configured manually or supplied through development configuration.

Do not disable WebRTC's mandatory transport protections, including DTLS/SRTP. Do not introduce insecure WebRTC configurations to make a connection work.

For local development, use the simplest practical network configuration. Do not add broad permanent platform security exceptions merely to accommodate a temporary local test.

## 5. Technology Stack

Use the following technologies as the preferred starting point. Verify current stable versions, platform support, compatibility and maintenance status before implementation.

### Kotlin Multiplatform

Use Kotlin Multiplatform for the viewer.

Required targets:
- Android.
- iOS.
- `wasmJs` for browsers.

Do not add desktop, WASI or other targets in this milestone.

### Compose Multiplatform

Preferred UI framework:
- Compose Multiplatform.

Use shared Compose UI for the main viewer experience where practical.

The browser target must use Kotlin/Wasm (`wasmJs`).

Compose Multiplatform web support is currently less mature than its Android and iOS support. Verify the current stability status and known limitations. Nevertheless, WebAssembly is a required deliverable and must not be dropped or replaced with a standalone JavaScript application.

If a particular UI component cannot be shared, isolate the platform-specific implementation behind a small interface.

### WebRTC — Important dependency decision

**Do not use `webrtc-kmp` or add it as a project dependency.**

Use platform-native WebRTC implementations behind a shared Kotlin abstraction.

Use prebuilt binary distributions of Google's libwebrtc. **Do not build WebRTC from source.** Google no longer publishes official mobile binaries (`org.webrtc:google-webrtc` and the `GoogleWebRTC` pod are abandoned), so use the maintained community builds listed below. They are built from Google's libwebrtc and expose its standard API (`org.webrtc.*` on Android, `RTC*` Objective-C classes on iOS).

Preferred implementation strategy:

#### Android

Use `io.github.webrtc-sdk:android` from Maven Central (a build of Google's libwebrtc, `org.webrtc` API). Pin the version in the Gradle version catalog.

Responsibilities:
- Create and manage peer connections.
- Handle SDP offers and answers.
- Handle ICE candidates.
- Receive remote video tracks.
- Render remote video using the native WebRTC renderer.

#### iOS

Use the prebuilt WebRTC `xcframework` from `webrtc-sdk/Specs` (Swift Package, Google's libwebrtc, Objective-C `RTC*` API). Use the same version as the Android library (`io.github.webrtc-sdk:android`), so both platforms run the same libwebrtc build. CocoaPods is not used.

Responsibilities:
- Create and manage peer connections.
- Handle SDP offers and answers.
- Handle ICE candidates.
- Receive remote video tracks.
- Render remote video using the native WebRTC renderer (`RTCMTLVideoView`).

**Decided integration approach (option B): Kotlin implementation via Kotlin's SwiftPM import.**

- The iOS WebRTC client is written in Kotlin in `iosMain` and calls the WebRTC Objective-C API through cinterop. It mirrors the Android implementation in `androidMain`.
- The package is declared in Gradle with `kotlin { swiftPMDependencies { swiftPackage(url = "https://github.com/webrtc-sdk/Specs.git", version = ..., products = listOf("WebRTC")) } }`. The version comes from the version catalog, which is the single place where WebRTC versions are pinned.
- The Xcode project builds the Kotlin framework with the standard `embedAndSignAppleFrameworkForXcode` build phase. The Kotlin-generated SwiftPM linkage package is added to the Xcode project once with `./gradlew :shared:integrateLinkagePackage` (with `XCODEPROJ_PATH` pointing at the Xcode project). The result is committed. Do not add WebRTC to the Xcode project by hand.
- SwiftPM import is experimental in Kotlin 2.5. If it blocks the milestone, switch to option C: a Gradle task downloads and verifies the pinned `xcframework`, a `.def` file configures cinterop, and the Xcode project embeds the same framework. Option C must not change the Kotlin WebRTC code.
- Option A (Swift implementation) was rejected because it would duplicate the WebRTC logic in two languages and force callback-only interfaces.

Keep framework integration isolated from common Kotlin code.

#### WebAssembly

Use the browser's native WebRTC implementation through JavaScript interoperability.

Use browser APIs such as:
- `RTCPeerConnection`.
- `RTCSessionDescription`.
- `RTCIceCandidate`.
- `MediaStream`.
- `MediaStreamTrack`.
- HTML video elements.

The browser must receive media directly through WebRTC. Do not introduce a separate media transport for the browser.

Use Kotlin/Wasm JavaScript interoperability to access the browser APIs. Keep JavaScript-specific implementation details in the Wasm source set or a small dedicated adapter.

Do not attempt to compile Android or iOS WebRTC SDKs for WebAssembly.

### Shared WebRTC abstraction

Keep platform-specific WebRTC implementations behind a common interface.

For example:

```kotlin
interface WebRtcClient {
    val state: StateFlow<PeerConnectionState>

    suspend fun createAnswer(
        offer: SessionDescription
    ): SessionDescription

    suspend fun addIceCandidate(
        candidate: IceCandidate
    )

    fun close()
}
```

This is an illustrative interface, not a mandatory API. Adapt it to the actual signaling protocol and negotiation flow.

Use `expect`/`actual` or dependency injection to provide platform-specific implementations.

Common Kotlin code must not expose Android, iOS or browser-specific WebRTC types.

The shared abstraction should cover the operations genuinely needed by the viewer, not attempt to reproduce the entire native WebRTC API.

### Networking and signaling

Preferred shared technologies:
- Ktor Client where its engines support the target.
- Ktor WebSockets plugin where supported.
- Kotlin Coroutines and Flow.
- kotlinx.serialization.

The WebSocket implementation must work on Android, iOS and WebAssembly.

If a single Ktor implementation does not work consistently across all targets, define a common signaling interface and use suitable platform-specific WebSocket adapters.

For WebAssembly, the browser's native WebSocket API is an acceptable implementation.

Use shared serializable Kotlin data models for signaling messages where practical.

The signaling implementation must match the existing Go server's actual protocol. Inspect its source code before defining message models or changing message formats.

Do not independently invent a new signaling protocol.

### Other libraries

Use only when needed:
- Compose Multiplatform Navigation for navigation.
- Kotlin Coroutines and Flow for asynchronous operations and observable state.
- kotlinx.serialization for JSON.

Prefer manual dependency construction over introducing a dependency injection framework for this small MVP.

Avoid unnecessary libraries and abstractions.

## 6. Mobile and Web Application Architecture

Keep the architecture straightforward and maintainable.

Suggested logical separation:

- `ui`: shared Compose screens and UI components.
- `presentation`: screen state and user actions.
- `domain`: viewer operations and shared application models.
- `data`: signaling and connection coordination.
- `platform`: Android, iOS and Wasm-specific integrations.

A possible shared API:

```kotlin
interface StreamConnection {
    val state: StateFlow<ConnectionState>

    suspend fun connect(
        signalingUrl: String,
        room: String
    )

    suspend fun disconnect()
}
```

The exact API may be adjusted to fit the selected implementations.

Keep the following concerns separate:

1. Signaling WebSocket lifecycle.
2. WebRTC peer connection lifecycle.
3. SDP and ICE exchange.
4. Remote video track handling.
5. Platform-specific video rendering.
6. UI state and user interactions.

Do not make Compose screens responsible for WebRTC protocol logic.

### Video rendering

Video rendering is platform-sensitive.

Use the native WebRTC renderer on Android and iOS, integrated into Compose through appropriate platform interop.

For WebAssembly:
- Use the browser's native HTML video element.
- Attach the received `MediaStream` to the video element.
- Ensure autoplay and playback behavior is handled correctly.
- Handle browser permission and playback restrictions where applicable.
- Keep browser DOM and JavaScript interop outside common code.

Provide a common video surface abstraction where practical, with platform-specific rendering implementations.

The remote video must be actual live video, not a placeholder, screenshot or simulated preview.

## 7. Viewer User Experience

Keep the MVP interface minimal and consistent across targets.

The viewer should provide:

- Signaling server URL configuration.
- Room name configuration.
- Connect action.
- Disconnect action.
- Live video area.
- Connection status.
- Useful error information.

Suggested connection states:

- Disconnected.
- Connecting to signaling server.
- Joining room.
- Negotiating WebRTC.
- Connecting media.
- Connected.
- Reconnecting, if supported.
- Failed.

Do not build stream discovery, device management or advanced settings.

A manually configured server URL and room are sufficient.

The UI should remain responsive while network and WebRTC operations are in progress.

## 8. Signaling and WebRTC Integration

Before implementing the viewer, inspect the existing signaling server and streamer.

Document the actual message formats and negotiation roles.

Verify:
- Which peer creates the SDP offer.
- Which peer creates the SDP answer.
- How room membership is represented.
- How messages are routed.
- How ICE candidates are represented.
- How disconnects are handled.
- Whether ICE candidates can arrive before remote descriptions are set.

The viewer must implement the protocol that already exists.

For the expected single-publisher/single-viewer flow, the streamer may be the offerer and the viewer the answerer. Confirm this from the actual implementation before coding.

Handle:
- SDP offer and answer.
- Local and remote descriptions.
- Local and remote ICE candidates.
- ICE candidate ordering and buffering if needed.
- Peer connection state changes.
- Signaling connection loss.
- Cleanup of WebRTC and WebSocket resources.

Do not assume that a working signaling connection guarantees a working media connection.

Verify actual ICE connectivity and inspect candidate information when debugging.

Start with same-LAN connectivity. Do not introduce a TURN deployment into the MVP unless testing demonstrates that it is necessary to meet the agreed acceptance criteria.

## 9. Configuration

Keep development configuration simple.

The viewer should allow the signaling server URL and room name to be configured without recompiling the application.

Use suitable development defaults only when safe and practical.

Do not hardcode a developer's personal IP address into shared source code.

Document how to configure:
- Signaling server URL.
- Room name.
- Any required ICE server configuration.
- Android and iOS development network settings.
- Browser development server and access URL.

Remember:
- `localhost` on a mobile device refers to the device itself, not the Linux streaming machine.
- A browser viewer must be served from a suitable origin for the required browser APIs.
- Production browser deployments generally require HTTPS for secure-context features.

Fixed development settings:
- **Ports:** `pi-signaling-server` listens on `:8080`. The Wasm browser development server runs on `:8081`, so that both can run on the same machine. Do not use `:8080` for any viewer development server.
- **Signaling URL:** plain `ws://<host>:8080/join?room=<room>`. TLS (`wss://`) is not used in the MVP.
- **Android emulator:** the host machine is `10.0.2.2`, so use `ws://10.0.2.2:8080`. Media still flows directly between the emulator and the Pi through the emulator's NAT.
- **Android cleartext:** allow cleartext `ws://` only in the debug build, through a debug-only `network_security_config.xml` (debug source set or manifest placeholder). Release builds keep cleartext disabled. Required permissions: `INTERNET`, `ACCESS_NETWORK_STATE` and `ACCESS_LOCAL_NETWORK`. Android 17 (API 37) blocks LAN sockets (signaling and WebRTC) for apps targeting it until the runtime permission `ACCESS_LOCAL_NETWORK` ("Nearby devices") is granted; the viewer requests it when the user taps Connect. Do not request `CAMERA` or `RECORD_AUDIO`.
- **iOS simulator:** the simulator shares the Mac's network, so `localhost` reaches a signaling server running on the Mac.
- **iOS deployment target:** 18.5 (Xcode project and `swiftPMDependencies.iosMinimumDeploymentTarget`). Compose Multiplatform's bundled ICU object is built for iOS 18.5, and a lower target produces a linker warning.
- **iOS Info.plist:** add `NSLocalNetworkUsageDescription`, which is required for the local network permission prompt and LAN ICE connectivity. Plain `ws://` to IP addresses needs no App Transport Security exception. Add a narrow ATS exception only if a hostname is used. Do not add `NSCameraUsageDescription` or `NSMicrophoneUsageDescription`.
- **ICE:** use the Google STUN server (`stun:stun.l.google.com:19302`), matching `pi-streamer`. Do not use TURN.

## 10. Repository and Code Organization

The project may contain separate application directories or repositories.

Use the existing structure if it is already established.

The expected application names are:

```text
pi-signaling-server/
pi-streamer/
pi-viewer/
```

Do not rename applications or introduce alternative names.

Keep `pi-viewer` independently buildable.

For a new KMP application, use the official Kotlin Multiplatform project structure as a starting point, then simplify it to the actual requirements.

Keep Gradle dependency versions centralized using a version catalog where practical.

Keep platform-specific source sets and dependencies isolated.

Do not commit generated build artifacts, local machine configuration, signing keys or secrets.

## 11. Development Workflow

Follow this workflow throughout the single milestone.

### Inspect first

Before making changes:
- Inspect the repository structure.
- Read existing documentation.
- Read the signaling server implementation.
- Read the streamer implementation.
- Identify existing message formats and WebRTC negotiation behavior.
- Check current build and test commands.
- Identify existing working functionality.

Do not assume the previous documentation accurately describes every implementation detail.

### Validate platform feasibility early

Before implementing the full UI:
- Create or validate the KMP project with Android, iOS and `wasmJs` targets.
- Verify that Compose Multiplatform builds for all three targets.
- Validate native WebRTC dependency integration on Android.
- Validate native WebRTC framework integration on iOS.
- Validate browser WebRTC API access from Kotlin/Wasm.
- Validate remote video rendering on each target.
- Validate WebSocket connectivity on each target.

Do not use `webrtc-kmp`.

If any platform integration is blocked, investigate the native platform API and isolate the solution behind the shared interfaces. Report technical limitations clearly.

### Build incrementally

Develop the system as one integrated deliverable.

Useful technical checkpoints include:
- Validate the KMP project and all required targets.
- Validate native WebRTC integration.
- Validate browser WebRTC integration.
- Establish WebSocket signaling.
- Establish WebRTC negotiation.
- Render remote video on Android.
- Render remote video on iOS.
- Render remote video in the Wasm browser application.
- Validate the full end-to-end flow on all targets.

These are implementation checkpoints within the one milestone, not separate project milestones.

### Preserve working code

- Do not rewrite functioning applications without a clear reason.
- Avoid unrelated refactoring.
- Keep changes focused.
- Prefer small, reviewable changes.
- Explain architectural changes.
- Update documentation when behavior or configuration changes.

### Test continuously

After relevant changes:
- Build the affected application.
- Run relevant unit tests.
- Run Android builds.
- Run iOS builds.
- Run Wasm browser builds.
- Test on real devices where required.

Do not report a build or test as successful unless it was actually executed and passed.

## 12. Testing Requirements

### Signaling tests

Verify:
- WebSocket connection.
- Room joining.
- Correct message routing.
- SDP exchange.
- ICE exchange.
- Disconnect handling.

### WebRTC tests

Verify:
- Peer connection creation.
- SDP negotiation.
- ICE connection.
- Remote video track reception.
- Video rendering.
- Resource cleanup.

### Android

Verify the viewer on an Android device or emulator, with at least one real-device end-to-end test if possible.

### iOS

Verify:
- iOS framework linking.
- Application build.
- WebRTC initialization.
- Remote video rendering.
- Network connectivity to the signaling server.

At least one real iOS device should be used for end-to-end validation when available. Simulator success alone is not sufficient evidence of real-device behavior.

Current decision: test iOS on the **iOS Simulator only** for now. Real-device testing (which needs a connected iPhone and an Apple Development Team for signing) is deferred. Report the iOS real-device criteria as unverified until that test is done.
### WebAssembly

Verify:
- `wasmJs` compilation.
- Browser application startup.
- Browser WebSocket connection.
- Browser WebRTC peer connection.
- SDP and ICE negotiation.
- H.264 reception and playback in the target browser.
- Correct handling of browser video element lifecycle.
- Disconnect and reconnect behavior.

Use a browser with the required WebAssembly GC and exception-handling support.

Test actual browser playback, not merely successful Wasm compilation.

### Full integration test

Demonstrate the following flow independently for each viewer target:

```text
Linux camera
    |
    v
pi-streamer
    |
    | WebRTC media
    |
    +--------------------------+
    |                          |
    v                          v
pi-signaling-server       WebRTC connection
    |                          |
    | WebSocket signaling      |
    |                          |
    +----------+---------------+
               |
               v
           pi-viewer
               |
       +-------+-------+
       |       |       |
       v       v       v
    Android   iOS    Browser
                    (Wasm)
       |       |       |
       v       v       v
    Live     Live    Live
    video    video   video
```

The diagram is conceptual: the signaling server relays signaling messages, while the actual media travels over the WebRTC connection.

## 13. Acceptance Criteria

The single milestone is complete only when all applicable criteria are satisfied:

- [ ] `pi-signaling-server` starts and accepts WebSocket connections.
- [ ] `pi-streamer` captures live H.264 video from a Linux camera.
- [ ] The streamer joins the configured signaling room.
- [ ] The Android viewer connects to the signaling server.
- [ ] The iOS viewer connects to the signaling server.
- [ ] The Wasm browser viewer connects to the signaling server.
- [ ] All three targets complete SDP and ICE negotiation.
- [ ] Android receives and displays live video.
- [ ] iOS receives and displays live video.
- [ ] The browser receives and displays live video.
- [ ] All targets support clean disconnection.
- [ ] All targets can reconnect without restarting the application.
- [ ] Connection failures provide useful diagnostic information.
- [ ] WebRTC and WebSocket resources are released correctly.
- [ ] Relevant builds and tests pass.
- [ ] Documentation explains how to run and test the complete system on all targets.

If any criterion cannot be verified because hardware, an iOS development environment or network access is unavailable, report it explicitly as unverified. Do not claim the milestone is complete.

## 14. Future Direction

Do not implement future features unless they are necessary for the current milestone.

Potential future capabilities include:
- Audio capture and playback.
- Multiple streaming devices.
- Multiple simultaneous viewers.
- Stream discovery and management.
- Authentication and authorization.
- TURN infrastructure.
- Recording.
- Additional Linux media sources.
- Desktop clients.
- Improved connection resilience and monitoring.

Keep the current architecture extensible enough to accommodate these capabilities without implementing them prematurely.

## 15. Agent Reporting

When reporting progress, include:

- What was inspected.
- What was implemented.
- Important technical decisions and their rationale.
- Files and applications changed.
- Build and test commands executed.
- Actual build and test results for Android, iOS and Wasm.
- Known issues and unverified behavior.
- Remaining acceptance criteria.

Distinguish clearly between implemented, tested and verified behavior.

Do not mark the single milestone complete until end-to-end video streaming has been demonstrated on Android, iOS and the Wasm browser application.

## Guiding Principle

Build the smallest complete and reliable end-to-end system.

Prioritize working media transport, correct signaling, Android/iOS/WebAssembly compatibility and maintainable code over abstractions, optional features or premature production hardening.

# Project guidance for agents

## Purpose and priorities

This repository is for a signaling server and a video-streaming application that runs on Raspberry Pi and other Linux systems. The goal is to stream video to viewers on mobile devices and in browsers using WebRTC. Treat `pi-streamer/` as the **main streaming application** and `pi-signaling-server/` as the **main signaling component**. `pi-stream/` are supporting projects, not the primary implementation. Prefer changes to the main components unless a task explicitly calls for work in a supporting project.

## Directory map

- `pi-streamer/`: primary Go video sender. Reads hardware-encoded H.264 straight from a V4L2 camera (no ffmpeg) and publishes it via WebRTC (pion v3). Includes the browser receiver pages. See its README for flags.
- `pi-signaling-server/`: Go WebSocket signaling server. Relays signaling messages between peers in a room (`/join?room=...`). Has Go tests.
- `pi-viewer/`: Kotlin Multiplatform viewer (Android, iOS, wasmJs browser) with shared Compose UI. See `pi-viewer/README.md` for build, run, configuration and test instructions.

Each Go project is its own module. Run Go commands from the relevant directory rather than assuming a root Go module.

## Crucial files

- `pi-streamer/main.go`: flags, WebRTC API setup (H.264 only, default interceptors for NACK/RTCP), the camera-to-sender frame queue (drops up to the next keyframe if the sender falls behind), and the signaling event loop.
- `pi-streamer/session.go`: one viewer `PeerConnection`. It sends the offer, applies the answer and ICE candidates, packetizes frames with RTP timestamps from capture time, turns PLI/FIR into encoder keyframes, and waits for a keyframe before sending.
- `pi-streamer/video_capture.go`: V4L2 capture via `github.com/blackjack/webcam`. It sets encoder controls (profile/level/bitrate/I-frame period/repeat SPS-PPS), uses 8 buffers, and merges SPS/PPS-only buffers into the next picture.
- `pi-streamer/h264_sps.go` (+ `_test.go`): SPS rewrite that crops the right edge (`-crop-right`).
- `pi-streamer/signaling.go`: WebSocket client and the `SignalMessage` envelope.
- `pi-streamer/index.html`: main browser viewer. `receiver-h264.html` is an alternative viewer with the same protocol.
- `pi-signaling-server/main.go`: room routing. When a peer joins, the server sends `{"type":"join"}` to the other room members.
- `pi-viewer/shared/src/commonMain/.../presentation/ViewerController.kt`: the viewer's protocol state machine (one signaling connection, a new peer per offer, candidate relay, media timeout diagnostic, stats polling). Covered by `commonTest` with fake signaling and WebRTC.
- `pi-viewer/shared/src/{androidMain,iosMain,wasmJsMain}/.../webrtc/`: the platform `WebRtcEngine` implementations (`org.webrtc`, `RTC*` via cinterop, browser `RTCPeerConnection` via `js()` glue). `ui/VideoSurface.*.kt` are the native renderers.

## Signaling protocol

Messages are `{"type", "data", "room"}`. The sender is always the offerer. It sends an `offer` when it connects to the signaling server, when it receives `join` (a viewer joined), and after a session fails or closes. Viewers must create a **new** `RTCPeerConnection` for every offer. `candidate` messages flow both ways and the sender queues them until the answer arrives. The sender also holds its own local candidates until the offer has been sent: pion starts gathering in `SetLocalDescription`, and a candidate sent ahead of the offer was dropped by viewers (or applied to their previous connection), which left only the server-reflexive candidate and made LAN ICE fail. The sender handles one viewer at a time: a newly joining viewer replaces the current session. When changing the protocol, update the sender, the server and both receiver pages together.

## Hardware and test setup

- **RP1** (the Raspberry Pi used for testing): `ssh zebul@192.168.0.213` (alias `rpi1-ssh` in `~/.zshrc` on the dev Mac). It is a Raspberry Pi Model B Rev 2: ARMv6, single core at 700 MHz, 364 MB RAM, Raspbian 32-bit, wired Ethernet. Build with `make pi` (GOARM=6). The camera is `/dev/video0` (`bcm2835_v4l2`/mmal), which has a hardware H.264 encoder. List its controls with `v4l2-ctl -d /dev/video0 -l`.
- Another Pi exists as `rpi5-ssh` (`zebul@192.168.0.217`). It is not used by this project so far.
- On RP1 the sender is installed at `~/tmp/pi-streamer` (`make pi` produces `pi-streamer`; `pi-signaling-server`'s `make build` produces `pi-signaling-server`). An older binary named `play-from-disk2` (the sender's former name) may still be in `~/tmp`; it is obsolete. `~/tmp/run.sh` holds the user's launch command; check its signaling address before relying on it. Run it in the background with logs, for example: `cd ~/tmp && nohup ./pi-streamer -signal-addr "ws://<dev-machine-ip>:8080/join?room=default" > pfd2.log 2>&1 < /dev/null &`.
- Stop it with `pkill -x pi-streamer`. Do **not** use `pkill -f pi-streamer` over ssh: it matches and kills the ssh shell itself.
- The signaling server normally runs on the dev machine (`./pi-signaling-server -addr :8080`). The browser opens `pi-streamer/index.html` as a local file and connects to `localhost:8080`. The dev Mac may need Go installed (`brew install go`).
- The camera's ISP outputs a bright last pixel column even in raw YUV. That is why `-crop-right` defaults to 2.
- E2E check: drive real Chrome with Playwright, click Connect and poll `pc.getStats()` `inbound-rtp` once per second. `framesDecoded` must grow by about 30 every second, with `packetsLost`/`freezeCount` near 0. Also test a sender restart, Disconnect/Connect and a page reload. Watch the sender's 10 s `camera:` stats line: fps, max frame gap, queue depth, dropped frames.
- RP1 has very little CPU (about 40-60% used while streaming 640x480@30 at 1.5 Mbit/s). Anything else running on it, such as `htop` or `strace` attached to the sender, causes visible frame-rate drops. Avoid per-frame logging.

Keep Raspberry Pi and other Linux targets, mobile browser compatibility (Constrained Baseline H.264 works on iOS Safari) and the WebRTC offer/answer/ICE flow in mind. Validate changes with the relevant module's tests and build and, where possible, an end-to-end sender-to-viewer check.

## Network map (home LAN 192.168.0.0/24, DHCP, so IPs may change)

- `192.168.0.213`: RP1 (sender, camera).
- Dev Mac (agent host): was `192.168.0.138`, and `192.168.0.173` on 2026-12-17. Always check with `route get 192.168.0.213 | awk '/interface/{print $2}' | xargs ipconfig getifaddr`, because the interface may be a USB/Thunderbolt Ethernet (`en9`) rather than `en0`.
- `192.168.0.173`: also used to be the user's other machine. `~/tmp/run.sh` on RP1 points its signaling address there, and the user may be ssh'd into RP1 from another machine at the same time as you.
- `192.168.0.174`: the hardcoded default of `-signal-addr`. It is probably stale, so always pass `-signal-addr` explicitly.

## Runbook (dev Mac -> RP1 -> Chrome)

`./run-servers.sh` (repository root, see `README.md`) automates steps 1 and 2: it builds and tests both Go programs, starts pi-signaling-server (log `.run/pi-signaling-server.log`), deploys and starts pi-streamer on RP1 with this machine's detected LAN address, and follows both logs (Ctrl+C stops both). Use `--detach`, `status` and `stop` for background use. The manual steps:

```sh
# 1. Signaling server on the dev Mac
cd pi-signaling-server && make test && make build \
  && (nohup ./pi-signaling-server -addr :8080 > /tmp/signaling.log 2>&1 &)

# 2. Build, deploy and run the sender on RP1
cd pi-streamer && make test && make pi
ssh zebul@192.168.0.213 'pkill -x pi-streamer; sleep 1'
scp pi-streamer zebul@192.168.0.213:tmp/pi-streamer
ssh zebul@192.168.0.213 'cd tmp; nohup ./pi-streamer -signal-addr "ws://<mac-ip>:8080/join?room=default" > pfd2.log 2>&1 < /dev/null &'
ssh zebul@192.168.0.213 'tail -f tmp/pfd2.log'   # expect "camera: 30.0 fps ... 0 dropped" every 10 s

# 3. Viewer: open pi-streamer/index.html (file://) and click Connect (server localhost:8080),
#    or run pi-viewer (see pi-viewer/README.md):
cd pi-viewer && ./gradlew :androidApp:installDebug                 # emulator: server ws://10.0.2.2:8080
cd pi-viewer && ./gradlew :webApp:wasmJsBrowserDevelopmentRun       # http://localhost:8081
# iOS: open pi-viewer/iosApp/iosApp.xcodeproj, run on a simulator (server ws://localhost:8080)
```

- Only one viewer per room. pi-signaling-server broadcasts offers to every room member, so a second viewer (for example an app left running on the emulator or simulator) answers too and the viewers take the stream from each other. Stop other viewers before an E2E check (`adb shell am force-stop com.pistream.viewer`, `xcrun simctl terminate <udid> com.pistream.viewer`). The sender logs `set answer: InvalidModificationError` when this happens.
- The wasm dev server (`wasmJsBrowserDevelopmentRun`) is not continuous: restart it after code changes, or use `-t`.

- Kill the old process **before** `scp`. Overwriting a running binary fails with "text file busy" or leaves the old process running.
- Redirect stdin from `/dev/null` and run with `nohup`, otherwise the ssh command hangs or the process dies with the session.
- Binaries (`pi-streamer`, `pi-signaling-server`) are git-ignored. Do not commit them.
- Healthy Chrome stats (`inbound-rtp`, kind video): `framesDecoded` grows by about 30/s, `keyFramesDecoded` grows by about 1/s, `packetsLost=0`, `pliCount` stays low, `jitterBufferDelay/jitterBufferEmittedCount` is about 20-40 ms, and the video is 638x480 (640 minus the 2 px crop).
- The E2E Playwright scripts used so far lived in `/tmp` and are gone. Recreate them with `npm i playwright` and `chromium.launch({ channel: 'chrome', headless: false })` (uses the installed Google Chrome). In `index.html`, `pc` is a top-level `let`, so `page.evaluate(() => pc.getStats())` works.
- pi-viewer E2E driving:
  - Browser (Compose canvas): locate buttons with `page.getByRole('button', { name: 'Connect', exact: true })`, but click with `page.mouse.click` at its bounding box center (the canvas intercepts pointer events). Poll `document.querySelector('video').getVideoPlaybackQuality().totalVideoFrames` (+30/s).
  - Android emulator: `adb shell input tap <x> <y>`, read the UI (including the stats line "638 × 480 · 30 fps · 0 packets lost") with `adb exec-out uiautomator dump /dev/tty`. Rotate with `adb shell settings put system user_rotation 1`.
  - iOS Simulator: there is no Simulator.app GUI with Xcode 27 here, and `simctl` cannot tap. Use the AXe CLI release binary (`https://github.com/cameroncooke/AXe/releases`, unpack to `/tmp/axe`; Homebrew is Nix-managed and refuses untrusted taps): `axe tap --label Connect --udid <udid>`, `axe describe-ui --udid <udid>`. Screenshots: `xcrun simctl io <udid> screenshot out.png`.

## Pitfalls learned the hard way (do not regress)

- `blackjack/webcam`:
  - `ReadFrame()` re-queues the V4L2 buffer **before** you copy it, so the driver can overwrite the frame mid-copy and corrupt the H.264. Always use `GetFrame()`, copy, then `ReleaseFrame()`.
  - The default buffer count is 256 (about 8.5 s of hidden latency at 30 fps). Call `SetBufferCount` before `StartStreaming`.
  - `WaitForFrame(timeout)` takes **seconds**, not milliseconds.
- bcm2835 encoder controls:
  - Use the real IDs: `h264_i_frame_period=0x990a66`, `repeat_sequence_header=0x9909e2`, `force_key_frame=0x9909e5`, `h264_profile=0x990a6b`, `h264_level=0x990a67`, `video_bitrate=0x9909cf`. Older code used a nonexistent "GOP size" ID `0x990904`.
  - Set profile and level before `STREAMON`.
  - Controls persist across opens, so a previous run's settings stay active until changed.
  - Without `repeat_sequence_header=1`, SPS/PPS appear only once at stream start, and viewers joining later can never decode.
  - The driver can deliver SPS/PPS in their own buffer. These must be merged into the next picture rather than sent as a separate sample.
- pion:
  - `TrackLocalStaticSample` advances the RTP timestamp even for samples that produce no packets, such as SPS/PPS-only samples. It also stamps timestamps from `Duration`, which drifts.
  - For both reasons the sender uses `TrackLocalStaticRTP` plus its own `rtp.Packetizer`, with timestamps from capture time.
  - `RegisterDefaultInterceptors` is required for NACK retransmission and RTCP sender reports.
  - RTCP must be read from the `RTPSender` (`ReadRTCP`), both for interceptors and to see PLI/FIR.
- WebRTC flow:
  - Send local ICE candidates only after the offer (see Signaling protocol).
  - Android `SurfaceViewRenderer` inside Compose stretches to the exact size it is given; `SCALE_ASPECT_FIT` alone does not letterbox. Size it from `onFrameResolutionChanged` (see `VideoSurface.android.kt`).
  - HTML elements embedded with `HtmlElementView` are drawn above the Compose canvas, so `Modifier.clip` does not apply (use CSS `border-radius`) and Compose content cannot overlay them.
  - A browser that already has a remote description cannot apply a new offer from a restarted sender, so it needs a fresh `RTCPeerConnection`.
  - Do not pre-add `recvonly` transceivers on the answerer. They are not matched to the offer's m-lines.
- Pi camera image: the ISP produces a white last column at every resolution (1-2 px). It is fixed by SPS cropping, not by changing the format. Verify a rewritten stream with `ffprobe -f h264`.
- RP1 performance: keep per-frame work and logging minimal. Before blaming the code for frame-rate drops, check `top`, `pgrep -a strace`, `pgrep -a htop` and `vcgencmd get_throttled` (it was `0x0`; 700 MHz, about 50 C).

## Debugging recipes on RP1

```sh
v4l2-ctl -d /dev/video0 -l                      # encoder/camera controls and current values
v4l2-ctl -d /dev/video0 --list-formats-ext      # formats (H264, YU12, MJPG, ...)
# raw capture without the app (stop pi-streamer first: the device is exclusive)
v4l2-ctl -d /dev/video0 --set-fmt-video=width=640,height=480,pixelformat=H264
v4l2-ctl -d /dev/video0 --stream-mmap --stream-count=60 --stream-to=/tmp/cap.h264
# then scp it back and inspect with: ffprobe -f h264 cap.h264 ; ffmpeg -i cap.h264 -f null -
```

ffmpeg/ffprobe are available on the dev Mac and on RP1. `python3` is available on RP1 for quick byte inspection.

## Known open items

- Only one viewer at a time: each `join` replaces the current session. Multi-viewer support would need one session per viewer and per-viewer addressing in pi-signaling-server, which currently broadcasts to the whole room. With two viewers in a room, both answer every offer; pi-viewer shows a "No media after 15 s" diagnostic in that case.
- The `join` message does not say who joined (pi-streamer reconnecting or another viewer), so viewers cannot tell the two apart.
- pi-signaling-server does not notify the sender when a viewer leaves. The sender notices through ICE failure after about 30 s, or through the next `join`.
- Chrome still reports a rare short hitch (`freezeCount` about 1 per 1-2 min, about 200 ms) caused by scheduling jitter on the single-core Pi. Video never stalls.
- `receiver-h264.html` registers its video element listeners inside `createPeerConnection`, so they duplicate on every offer (cosmetic log noise only). `index.html` registers them once.
- The README's default `-signal-addr` IP (`.174`) is stale and `~/tmp/run.sh` (`.173`) may not point to the dev Mac. Pass the address explicitly.
- pi-viewer: iOS has only been tested on the simulator (portrait), and Android only on the emulator. No automatic reconnect after the signaling connection is lost.
- `pi-streamer/go.mod` declares `go 1.26.1`. The Mac has Homebrew Go (1.27 at the time of writing), and there is no Go on RP1: always cross-compile.

## Architecture specification updates

Every change request made during an agent session is part of the project's architecture specification. Before implementing a request, identify the affected architecture specification in the relevant project folder and update it in the same change when the request changes behavior, deployment, interfaces, runtime responsibilities or operational procedures. Do not leave session-requested architecture decisions only in chat or code comments. If no suitable specification exists, create one in the affected project's documentation directory.

## Project-local deployment scripts

Every application project must provide standalone operational scripts under its own `scripts/` directory. Do not put project-specific installation logic only in the repository-level `scripts/` directory. The root scripts may orchestrate project scripts, but each project script must be independently runnable from the repository checkout and use the shared defaults in `config/development.sh`.

- `pi-signaling-server/scripts/build.sh` tests and cross-compiles the signaling server.
- `pi-signaling-server/scripts/run-locally.sh` builds and runs it on the development machine.
- `pi-signaling-server/scripts/install-service.sh` installs and enables the signaling systemd service, using its build script.
- `pi-signaling-server/scripts/uninstall-service.sh` removes only the signaling service.
- `pi-streamer/scripts/build.sh` tests and cross-compiles the streamer.
- `pi-streamer/scripts/run-locally.sh` builds and runs it against a local signaling server.
- `pi-streamer/scripts/install-service.sh` installs and enables the streamer systemd service, using its build script.
- `pi-streamer/scripts/uninstall-service.sh` removes only the streamer service.
- `scripts/install-services.sh` is orchestration only and delegates to those project scripts.
