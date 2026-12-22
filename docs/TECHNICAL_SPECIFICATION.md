# pi-stream - Technical Specification

Status: living document. This is the **single source of truth** for what pi-stream is and must
become: architecture, scope, protocols, technology decisions, deployment contract, current state,
known limitations and acceptance criteria. Other documents link here instead of restating it:

- Application `docs/` directories hold application-level detail only and must not contradict this
  file.
- [`AGENTS.md`](../AGENTS.md) holds agent process rules and operational know-how (hardware,
  runbook, pitfalls) only.
- `README.md` files are user-facing how-to guides.

When a fact changes, change it here first, then fix any document that disagrees.

Contents:

1. Product vision
2. System context
3. Applications and responsibilities
4. Domain model
5. Persistent data model
6. Authentication and machine pairing
7. Authorization
8. Communication and media architecture
9. Signaling protocol
10. Presence and runtime state
11. Security requirements
12. Technology decisions
13. Configuration and environments
14. Deployment
15. Current implementation baseline
16. The milestone and acceptance criteria
17. Testing and verification
18. Open decisions
19. Out of scope

---

## 1. Product vision

pi-stream is a lightweight, extensible, cross-platform real-time audio and video streaming
ecosystem. It lets Linux computers, especially Raspberry Pi, capture media and make it available
to the owner's remote clients on Android, iOS and the web.

The system must support:

- Video and audio streaming.
- Linux capture devices, including low-end Raspberry Pi hardware.
- Mobile (Android, iOS) and web (WebAssembly) clients.
- Reliable connections across different network environments (LAN, NAT, mobile networks).
- Multiple cameras per machine.
- Multiple viewers per camera.
- Future extensibility without unnecessary architectural complexity.

Guiding principle: build the smallest complete system that reliably captures audio and video on a
Linux machine and streams it to an authenticated viewer on Android, iOS or the web. Do not optimize
for hypothetical scale at the expense of a working end-to-end system.

## 2. System context

```text
                      HTTPS / REST                      HTTPS / REST
        pi-viewer  <-------------->  pi-account-server  <-------------->  pi-streamer
   (Android/iOS/Wasm)                (PostgreSQL)                        (Linux machine,
          |                               |                               1..n cameras)
          |                               | revoke (internal)                  |
          |            WSS                v               WSS                  |
          +--------------------->  pi-signaling-server  <----------------------+
          |                       (in-memory runtime state)                    |
          |                                                                    |
          +=================== WebRTC media (DTLS/SRTP) =======================+
                         direct P2P, STUN; TURN (coturn) as fallback
```

Three planes are strictly separate:

| Plane | Carried by | Never carries |
| --- | --- | --- |
| Account and inventory (durable) | `pi-account-server` over HTTPS | media, signaling |
| Signaling and control (runtime) | `pi-signaling-server` over WebSocket | media, durable inventory |
| Media | WebRTC between `pi-streamer` and `pi-viewer` (or via TURN) | account data |

The account server is not in the media path and is not needed for an established stream.

## 3. Applications and responsibilities

The application names below are fixed. Do not rename them or introduce alternatives.

### 3.1 `pi-account-server`

Go service (section 12.1), REST API in section 9.3. Authoritative source of account, machine, camera and ownership data.

- Account registration and authentication (email and password initially).
- Access and refresh token issuance.
- Machine pairing: pairing code issuance and redemption, machine credential issuance and
  revocation.
- Machine and camera inventory, including friendly names and availability status.
- Ownership validation.
- Stream authorization: issuing short-lived, signed stream grants.

### 3.2 `pi-signaling-server`

Coordinates connections between viewers and streamers. Go, WebSocket.

- Maintains persistent connections with streamers (authenticated by machine tokens, section 6.4).
- Handles viewer signaling connections (authenticated by access tokens; streams by grants).
- Tracks machine connectivity (online/offline).
- Routes WebRTC signaling messages (SDP, ICE) between a specific viewer session and a specific
  streamer session.
- Coordinates stream establishment and termination.
- Supports multiple viewers and multiple concurrent streams.

It never relays media and must not become the permanent store of account or inventory data.

### 3.3 `pi-streamer`

Runs on the physical machine that captures media. Go, Pion WebRTC.

- Discovers available cameras and audio devices, reports the camera inventory to
  `pi-account-server` and announces changes over signaling (section 10).
- Captures audio and video, preferring hardware encoders.
- Maintains an outbound persistent connection to the signaling server.
- Establishes one WebRTC session per viewer and camera, and sends media to authorized viewers.
- Stores and uses its machine identity and machine credential (`/var/lib/pi-stream/machine.json`,
  written by `pi-streamer pair -code XXXX-XXXX`). It never stores user credentials.
- Opens a capture device only while at least one viewer session needs it, and releases it when the
  last session ends.

One physical machine has exactly one logical `pi-streamer` installation and one machine identity,
which may expose multiple cameras.

### 3.4 `pi-viewer`

Client application to manage machines and watch their media. Kotlin Multiplatform with shared
Compose Multiplatform UI.

Screens: sign-in/registration; machines (presence, cameras, rename, remove, pairing code); watch
(video, statistics, event log, stop). There is no server or room field: the account server URL is
build-time configuration (section 13.2), everything else comes from the account.

- User registration, sign-in and sign-out.
- Listing, pairing, renaming and removing machines.
- Browsing cameras and their availability, renaming cameras.
- Starting and stopping streams; watching several cameras is allowed.
- Receiving and playing real-time audio and video.

Required targets: Android, iOS and WebAssembly (`wasmJs` in a browser). All three are required;
WebAssembly is not a future enhancement and must not be replaced by a standalone JavaScript app.
No desktop or WASI targets. The `wasmJs` target is the only web client; there are no
standalone HTML/JavaScript viewers (the former `pi-streamer/index.html` and `receiver-h264.html`
were removed on 2026-12-22).

The viewer is **receive-only**. "Camera", "preview" and "live video" always refer to the remote
camera of a Linux machine. The viewer never captures or sends local media and must not request
camera or microphone permissions.

## 4. Domain model

Keep the domain model deliberately small.

### Account

- One account is one user. There is no separate user entity.
- Email is the login identifier. The internal account ID is stable when the email changes.
- Password authentication initially. The model must allow later sign-in through Google, Apple or
  other identity providers; provider identity is conceptually separate from the account.

### Machine

- A physical computer running `pi-streamer`.
- Belongs to exactly one account.
- Has its own stable ID and its own machine credential.
- Exposes zero or more cameras.
- Reconnects on its own (after reboot or network loss) without the user signing in again.

### Camera

- A media source exposed by a machine. Belongs to exactly one machine.
- Has a stable logical ID, a technical `device_id` (identifies the OS device) and a friendly name
  editable by the owner (for example `Kitchen`, `Garden`).
- Is never deleted because it disconnects. Its status becomes `unavailable`, and the existing
  record is reused when the device reappears and identification is reliable (prefer stable
  identifiers such as `/dev/v4l/by-id/...` or bus info over `/dev/videoN`).

Audio devices are not domain entities. A camera may have one associated audio device, configured
on the machine (section 8.4); this is not persisted.

## 5. Persistent data model

PostgreSQL is the durable store, owned exclusively by `pi-account-server`. Other applications
access data only through its API.

Exactly four tables initially (three primary entities plus `sessions`):

```text
accounts
  id             uuid        PK
  email          text        NOT NULL, UNIQUE   -- stored lower-case
  password_hash  text        NULL   -- NULL allows future external identity providers
  created_at     timestamptz NOT NULL

machines
  id               uuid        PK
  account_id       uuid        NOT NULL FK -> accounts(id) ON DELETE CASCADE, indexed
  name             text        NOT NULL
  credential_hash  bytea       NULL, UNIQUE   -- SHA-256 of the machine credential; NULL means revoked
  created_at       timestamptz NOT NULL
  last_seen_at     timestamptz NULL

cameras
  id            uuid        PK
  machine_id    uuid        NOT NULL FK -> machines(id) ON DELETE CASCADE, indexed
  name          text        NOT NULL
  device_id     text        NOT NULL
  status        text        NOT NULL  -- 'available' | 'unavailable'
  created_at    timestamptz NOT NULL
  last_seen_at  timestamptz NULL
  UNIQUE (machine_id, device_id)

sessions                                  -- one row per signed-in viewer session
  id                  uuid        PK
  account_id          uuid        NOT NULL FK -> accounts(id) ON DELETE CASCADE, indexed
  refresh_token_hash  bytea       NOT NULL, UNIQUE   -- SHA-256 of the current refresh token
  previous_refresh_token_hash bytea NULL, UNIQUE     -- the token it replaced, for reuse detection
  expires_at          timestamptz NOT NULL
  created_at          timestamptz NOT NULL
  last_used_at        timestamptz NOT NULL
```

`sessions` exists because refresh tokens must be revocable (sign-out, theft detection), which is
impossible without server-side state (decided 2026-12-22).

Do not add persistent entities without a concrete requirement. In particular, not initially:
separate users table, organizations or memberships, roles or configurable permissions, separate
machine-credential tables, provider-identity tables, persistent stream-session tables, room
entities, message-broker infrastructure.

Pairing codes are not persisted: they live in the account server's memory (single instance). A
restart discards open codes, and the user requests a new one.

Schema changes are made through versioned migrations committed with the code
(`pi-account-server/migrations/`, applied by the server at startup).

## 6. Authentication and machine pairing

User authentication and machine authentication are separate mechanisms.

### 6.1 User authentication

- Email and password, hashed with Argon2id. Parameters are fitted to the host: on RP1 at least the
  OWASP minimum (19 MiB memory, 2 iterations, 1 thread), with the hashing time measured, because a
  login briefly competes with video encoding for the single core. Measured on RP1 (2026-12-22):
  about 1.7 s per hash when idle; a sign-in while streaming takes about 5 s because the account
  server runs at lower CPU priority (`Nice=10`) than the streamer, and the camera dropped no
  frames.
- Short-lived access tokens and longer-lived, rotating, revocable refresh tokens (section 6.3).
- Sign-out deletes the session: refreshing stops immediately, an already issued access token
  stays valid until it expires (at most 15 minutes). This is accepted.
- The account model stays compatible with future external identity providers.

### 6.2 Machine pairing

1. The signed-in user requests a pairing code in `pi-viewer`.
2. `pi-account-server` creates a short-lived, single-use, sufficiently random code bound to the
   account.
3. The user enters the code on the machine: `pi-streamer pair -code XXXX-XXXX [-name NAME]`
   (from the development machine: `pi-streamer/scripts/pair.sh XXXX-XXXX [NAME]`).
4. `pi-streamer` redeems the code with `pi-account-server`.
5. The server creates the machine record for the account.
6. The streamer receives its machine ID and a machine credential (shown only once; the server
   stores only its hash).
7. The streamer stores the credential locally with restrictive file permissions
   (`/var/lib/pi-stream/machine.json`, mode 0600) and uses it for all later connections. A running
   streamer picks up a new credential within 5 s (first pairing and re-pairing after removal).

Requirements: pairing codes are random, short-lived, single-use and rate-limited (format in
section 6.3). The streamer
never receives or stores the user's email or password. Machine credentials are revocable, and
removing a machine invalidates its credential immediately (including any open signaling
connection).

### 6.3 Tokens and credentials (decided 2026-12-22)

All short-lived tokens are JWTs signed with **Ed25519 (EdDSA)**:

- Only `pi-account-server` holds the private signing key, in a file readable only by its service
  user.
- `pi-signaling-server` verifies tokens offline with the public key(s) from a file named in its
  configuration. Tokens carry a `kid` header and verifiers accept a set of public keys, so keys can
  be rotated without downtime.
- Every JWT has `iss`, `aud`, `exp`, `iat` and a `typ` claim. Verification checks all of them
  strictly, so one token type can never be used as another.
- Library: `github.com/golang-jwt/jwt/v5`, shared verification code between the Go services.

| Token | Form | Lifetime | Content and rules |
| --- | --- | --- | --- |
| Access token | JWT, `typ=access` | 15 min | `sub` = account ID, `sid` = session ID. Used for the REST API and to authenticate viewer signaling connections. |
| Refresh token | Opaque, 256 random bits | 30 days, renewed on every use | Rotated on every refresh; only its SHA-256 is stored (`sessions.refresh_token_hash`). Presenting an already rotated token revokes the whole session (theft detection). |
| Machine token | JWT, `typ=machine` | 15 min | `sub` = machine ID, `acc` = owning account ID. Issued by `POST /v1/machine/token` in exchange for the machine credential. Authenticates streamer signaling connections (section 6.4). |
| Service token | JWT, `typ=service` | 60 s | Issued by the account server to itself for internal calls to the signaling server (section 6.4). |
| Stream grant | JWT, `typ=grant` | 60 s | `sub` = account ID, `sid`, machine ID, camera ID, unique `jti`. The signaling server remembers used `jti` values until they expire, so a grant is single-use. |
| Machine credential | Opaque, 256 random bits | Until revoked | Shown to the streamer once; only its SHA-256 is stored (`machines.credential_hash`). |
| Pairing code | 8 characters, unambiguous alphabet, shown as `XXXX-XXXX` (about 40 bits) | 10 min, single use | In memory. Failed attempts are rate-limited per client IP and per code. |

High-entropy secrets (refresh tokens, machine credentials) are hashed with SHA-256; a slow password
hash adds nothing for them. Passwords use Argon2id.

Rejected: opaque tokens with introspection (signaling would depend on the account server's
availability and add a call per connection); a shared HMAC secret (the signaling server could then
mint tokens); persisting pairing codes (an extra table for a 10-minute artifact).

### 6.4 Signaling connection authentication (decided 2026-12-22)

One mechanism for streamers and viewers:

1. The client obtains a token: the streamer exchanges its machine credential (bearer) at
   `POST /v1/machine/token` for a machine token; the viewer uses its access token.
2. The client opens the WSS connection (`/v1/ws`). Its first message must be
   `{"type":"hello","payload":{"token":"..."}}`, sent within 5 s, otherwise the server closes the
   connection. Tokens are never put in URLs (they would end up in logs).
3. The server binds the connection to the token's identity and expiry. Before expiry (streamer:
   after about 10 of 15 minutes) the client sends a fresh token over the open connection:
   `{"type":"auth","payload":{"token":"..."}}`. A connection whose token expires without a refresh
   is closed with a dedicated "token expired" close code; the client reconnects with a new token.

Machine removal:

- The account server clears `machines.credential_hash`, so the machine can obtain no new token.
- It calls `POST /internal/v1/machines/{id}/revoke` on the signaling server, authenticated with a
  service token. The signaling server closes the machine's connection immediately and rejects that
  machine ID for the maximum machine token lifetime (15 min), so a still-valid token cannot
  reconnect.
- If the revoke call fails, the machine is disconnected at the latest when its token expires.

Streamer behavior when the account server rejects its credential: stop fast retries, log clearly
that the machine was removed from the account and must be paired again, and retry rarely (for
example every 5 minutes).

Accepted trade-off: an account server outage longer than the machine token lifetime takes
streamers offline (open connections survive until their tokens expire). If this becomes a
problem, lengthen the machine token lifetime; immediate removal is handled by the revoke call.

Rejected: sending the machine credential to the signaling server (it would see the long-lived
secret and depend on the account server per connection); authenticating only at connect time
(removal would rely solely on the revoke call); protecting the internal endpoint by network
location only (couples security to the hosting topology).

## 7. Authorization

There is no configurable permission system. The policy is:

**An account can access the cameras of machines owned by that account.**

Stream establishment:

1. The viewer asks `pi-account-server` for a stream grant for (machine, camera).
2. The account server validates ownership and issues a stream grant (section 6.3): signed,
   valid 60 s, scoped to the account, viewer session, machine and camera, verified offline by the
   signaling server, single use.
3. The viewer presents the grant to `pi-signaling-server`, which verifies it before forwarding any
   stream request to the streamer.

The signaling server never trusts an unauthenticated or unscoped viewer request. Authorization
happens at stream establishment; the account server is not involved once media flows.

## 8. Communication and media architecture

### 8.1 Logical connections

| Connection | Protocol (deployed) | Purpose |
| --- | --- | --- |
| `pi-viewer` -> `pi-account-server` | HTTPS / REST, versioned (`/v1/...`) | Authentication, inventory, pairing codes, stream grants with ICE servers |
| `pi-streamer` -> `pi-account-server` | HTTPS / REST, versioned (`/v1/...`) | Pairing redemption, machine tokens with ICE servers, camera inventory reports |
| `pi-viewer` -> `pi-signaling-server` | WSS | Signaling and stream coordination |
| `pi-streamer` -> `pi-signaling-server` | WSS (outbound, persistent) | Machine presence and signaling |
| `pi-account-server` -> `pi-signaling-server` | HTTPS, service token | Internal calls such as machine revocation (section 6.4) |
| `pi-viewer` <-> `pi-streamer` | WebRTC (DTLS/SRTP) | Real-time audio and video |

The streamer only makes outbound connections, so it works behind NAT without port forwarding.

### 8.2 Media transport

- WebRTC for all real-time media. The browser receives media directly through its native WebRTC
  stack; no separate media transport.
- Prefer direct peer-to-peer connections. Use STUN for address discovery and TURN (`coturn`) when
  direct connectivity fails. coturn uses time-limited credentials derived from a secret shared
  with `pi-account-server` (TURN REST API scheme, about 1 hour validity). The account server
  returns the ICE server list (STUN and TURN with credentials) together with the stream grant to
  the viewer and together with the machine token to the streamer; deployed clients do not hardcode
  ICE servers.
- Never disable or weaken DTLS/SRTP or other mandatory WebRTC protections.
- Video: H.264 Constrained Baseline (works on iOS Safari and every target), hardware-encoded where
  available.
- Audio: Opus (WebRTC mandatory-to-implement codec, supported by every target), see section 8.4.
- The streamer is the offerer; the viewer answers. Every new offer gets a new peer connection on
  the viewer.

### 8.3 Multiple viewers and cameras (decided 2026-12-22)

1. One capture and encoding pipeline per camera, shared by all viewer sessions of that camera; no
   duplicate capture pipelines. Resolution, frame rate and bitrate come from the streamer's
   configuration for that camera and are identical for all of its viewers.
2. Every viewer session has its own bounded frame queue. A slow session drops frames up to the next
   keyframe on its own, without affecting other sessions.
3. Every session starts sending at a keyframe.
4. Keyframe requests (PLI/FIR from viewers, new sessions) are coalesced: at most one forced
   keyframe per second per camera, in addition to the periodic keyframe every second.
5. The streamer limits concurrent sessions with `-max-sessions` (default 4). A request beyond the
   limit ends with `stream.end` reason `busy`. Measured on RP1 at 640x480@30, 1.5 Mbit/s per
   session (2026-12-22): 1 session about 43 % CPU, no drops; 2 sessions about 72 %, 30 fps with
   occasional short drop bursts; 3 sessions about 90 % and about 40 dropped frames per second; 4
   sessions overloaded (19-26 fps). The per-session cost is SRTP encryption and packetization on
   the single ARMv6 core. Pi 1 deployments therefore use `-max-sessions 2` (set by
   `pi-streamer/scripts/install-service.sh` for `PI_TARGET=pi`; 4 for `pi64`).
6. No per-viewer bitrate adaptation and no simulcast: the hardware encoder produces a single
   stream. The bitrate is fixed; losses are repaired with NACK retransmission and keyframe
   requests.
7. Each selected camera has an independent WebRTC session per viewer. Starting or stopping one
   camera does not affect unrelated sessions. A capture device is open only while at least one
   session uses it.

Rejected: per-viewer adaptation (needs one encoder per viewer, impossible on the Pi 1); simulcast
(the hardware encoder cannot produce parallel layers); lowering the shared bitrate to the weakest
viewer (one poor connection degrades everyone; may be reconsidered later).

### 8.4 Audio (decided 2026-12-22)

Capture and encoding in `pi-streamer`:

1. Capture through ALSA (`libasound`) directly. No PipeWire or PulseAudio dependency (not present
   on Raspberry Pi OS Lite, an extra daemon on weak hardware). ALSA's plug layer converts sample
   rate and channel count when the device cannot deliver 48 kHz mono natively.
2. Encode in process with `libopus` through cgo: 48 kHz, mono, 32 kbit/s, 20 ms frames, low-delay
   application (CELT). Flag `-opus-complexity`, default 5; Raspberry Pi 1 deployments use 0.
3. Same lifecycle as video: one audio pipeline per camera, shared by all of its sessions (section
   8.3), open only while at least one session uses it. Audio and video RTP timestamps both derive
   from capture time, so receivers can synchronize them with the RTCP sender reports.
4. Build: cross-compile with `zig cc` for ARMv6 and arm64, dynamically linked against the target's
   system `libasound2` and `libopus0`. The build script prepares a local sysroot from the target
   once (headers and libraries). Audio code is built only for Linux (`linux && cgo`) with a stub
   otherwise, so `go test` keeps working on the development Mac. `install-service.sh` checks that
   the libraries are installed on the target.

Association of audio devices with cameras:

5. Automatic: an ALSA capture device and a V4L2 camera belonging to the same USB device (a webcam
   with a microphone) are associated.
6. Explicit: the repeatable flag `-audio-device <video device>=<ALSA PCM>`, for example
   `-audio-device /dev/video0=plughw:CARD=Device,DEV=0`. ALSA cards are referenced by name, never
   by number (numbers can change between boots). Explicit configuration overrides the automatic
   association.
7. At most one audio device per camera and one camera per audio device (capture devices can
   usually be opened only once). A camera without an associated audio device streams video only.
8. The association is not persisted. The streamer configuration is its only source; the viewer
   learns from the received tracks whether a stream has audio and shows audio controls only then.

Playback in `pi-viewer`:

9. Browser: start muted (autoplay policy) and offer an explicit unmute control. Android and iOS
   play audio immediately; iOS uses the `playback` audio session category. All targets have a mute
   toggle. The viewer never requests microphone permission.

Measured cost on the reference Pi 1 (2026-12-22, ffmpeg + libopus, synthetic pink noise, 48 kHz
mono, 32 kbit/s, 20 ms): about 14 % CPU at complexity 0 and about 20 % at complexity 5, on top of
40-60 % for 640x480@30 video. Audio fits for one or a few sessions, with little headroom.

Rejected for association: a nullable `cameras.audio_device_id` column (a second copy of a fact
owned by the streamer configuration, small benefit); audio devices as separate inventory entities
(new entity and UI without a concrete need).

Rejected: ffmpeg as a capture/encode subprocess feeding RTP over local UDP (second supervised
process, weaker lifecycle and timestamp control, ffmpeg in the media path); pure-Go ALSA
(`yobert/alsa`) with cgo Opus (cgo is needed anyway, and direct hardware access loses ALSA's format
conversion); pure-Go Opus encoders (none mature; Pion's Opus package only decodes).

## 9. Signaling protocol

### 9.1 Former protocol v0 (removed)

The unauthenticated room protocol v0 (`/join?room=`, broadcast to all room members, one viewer per
room) was removed on 2026-12-22 after `pi-streamer` and `pi-viewer` switched to v1.

### 9.2 Protocol v1 (decided and implemented 2026-12-22)

This section is the normative definition of v1. Implementations and their tests (server, streamer,
viewer) follow it; application docs link here instead of restating it.

**Transport**

- One endpoint: `wss://<signaling-host>/v1/ws` (`ws://` only on a development LAN).
- Authentication: `hello` as the first message, token refresh with `auth` (section 6.4). Tokens are
  never in URLs.
- Keepalive: WebSocket protocol pings from the server every 15 s (browsers answer automatically);
  there are no application-level ping messages. Presence consequences: section 10.
- Text frames with JSON, field names in camelCase, maximum message size 64 KB, per-connection
  message rate limit.

**Envelope**

```json
{"type": "offer", "stream": "3f2b8c1e-...", "id": "m42", "payload": {}}
```

| Field | Required | Meaning |
| --- | --- | --- |
| `type` | yes | Message type. |
| `stream` | for stream messages | Stream ID (UUID). |
| `id` | no | Sender-chosen message ID; `error` messages refer to it in `ref`. |
| `payload` | yes (may be `{}`) | Type-specific content. |

**Messages**

| Type | Direction | Payload |
| --- | --- | --- |
| `hello` | client -> server | `token`, `client: {app, version}` |
| `welcome` | server -> client | `role` (`viewer` or `machine`), `id` (account or machine ID) |
| `auth` | client -> server | `token` |
| `presence` | server -> viewer | `machines: [{machineId, online}]`, complete snapshot sent after `welcome` |
| `presence.changed` | server -> viewer | `machineId`, `online` |
| `inventory.changed` | machine -> server -> viewers of the account | `{}` from the machine; the server adds `machineId` |
| `stream.start` | viewer -> server | `grant`; `stream` is a new random UUID chosen by the viewer |
| `stream.start` | server -> machine | `cameraId` |
| `offer` | machine -> viewer | `sdp` |
| `answer` | viewer -> machine | `sdp` |
| `candidate` | both | `candidate`, `sdpMid`, `sdpMLineIndex` |
| `stream.end` | either party (or server) -> other party | `reason`: `stopped`, `unauthorized`, `camera_unavailable`, `machine_offline`, `busy`, `failed` |
| `error` | server -> client | `code`, `message`, `ref` (the `id` of the offending message, if any) |

**Rules**

1. Routing: the server keeps a table `stream -> (viewer connection, machine connection)` and
   forwards a stream message only to the other party, and only if the sender is a party of that
   stream. There is no broadcast.
2. Stream start: the server verifies the grant (signature, `typ`, expiry, unused `jti`, account
   and session match the viewer's connection) and that the machine is online, then sends
   `stream.start` to the machine. On any failure the viewer receives `stream.end` with the
   matching reason. After that: the machine sends the `offer`, the viewer the `answer`, candidates
   flow both ways (the existing ordering rules apply: a peer sends its candidates only after its
   description, and buffers remote candidates until the remote description is set).
3. Stream IDs are created by the viewer (UUID v4); the server rejects a duplicate ID with an
   `error`. This avoids a round trip and keeps the viewer state machine simple.
4. Loss of a signaling connection does not end established media. The server only drops routing
   for that connection's streams. A stream ends with an explicit `stream.end` or when WebRTC
   reports the peer connection `failed` or `closed`; the streamer then stops the capture device if
   no other session uses it (at the latest about 30 s after a viewer vanishes, through ICE consent
   expiry). Re-attaching signaling to a running stream after a reconnect is not supported.
5. Unknown message types are answered with `error` (`code: "unknown_type"`) and the connection
   stays open, so the protocol can be extended compatibly.
6. Close codes: `4400` invalid message, `4401` missing or invalid authentication, `4403` machine
   revoked, `4408` token expired.

**Example: start of a stream**

```json
{"type":"stream.start","stream":"3f2b8c1e-6a0d-4c1e-9f61-2d0b5c7a9e10","payload":{"grant":"eyJhbGciOiJFZERTQSIs..."}}
{"type":"stream.start","stream":"3f2b8c1e-6a0d-4c1e-9f61-2d0b5c7a9e10","payload":{"cameraId":"7c9e..."}}
{"type":"offer","stream":"3f2b8c1e-6a0d-4c1e-9f61-2d0b5c7a9e10","payload":{"sdp":"v=0..."}}
{"type":"answer","stream":"3f2b8c1e-6a0d-4c1e-9f61-2d0b5c7a9e10","payload":{"sdp":"v=0..."}}
{"type":"candidate","stream":"3f2b8c1e-6a0d-4c1e-9f61-2d0b5c7a9e10","payload":{"candidate":"candidate:1 1 udp ...","sdpMid":"0","sdpMLineIndex":0}}
{"type":"stream.end","stream":"3f2b8c1e-6a0d-4c1e-9f61-2d0b5c7a9e10","payload":{"reason":"stopped"}}
```

Shared Go definitions of all messages: `pi-common/protocol/signaling.go`; Kotlin:
`pi-viewer/shared/.../signaling/SignalingProtocol.kt`.

Rejected: server-generated stream IDs (extra round trip); ending streams when a signaling
connection closes (every short network drop on a phone would interrupt the video); closing the
connection on unknown message types (prevents compatible extension).

### 9.3 Account server REST API v1 (implemented 2026-12-22)

JSON over HTTP(S), base path `/v1`. Errors: HTTP status plus `{"error": code, "message": text}`.
Shared Go definitions: `pi-common/protocol/account.go`. CORS allows any origin (bearer tokens, no
cookies). Request bodies are limited to 16 KB.

| Method and path | Authentication | Purpose |
| --- | --- | --- |
| `POST /v1/accounts` | none, rate-limited | Register `{email, password}` (password 10-256 characters). |
| `POST /v1/sessions` | none, rate-limited | Sign in; returns access token, refresh token, `signalingUrl`. |
| `POST /v1/sessions/refresh` | refresh token in body | Rotate the refresh token, new access token. |
| `DELETE /v1/sessions/current` | access token | Sign out (deletes the session). |
| `GET /v1/machines` | access token | Machines of the account with their cameras. |
| `PATCH /v1/machines/{id}` | access token | Rename a machine. |
| `DELETE /v1/machines/{id}` | access token | Remove a machine; revokes it on the signaling server. |
| `PATCH /v1/cameras/{id}` | access token | Rename a camera. |
| `POST /v1/pairing-codes` | access token | New pairing code (10 min, single use). |
| `POST /v1/stream-grants` | access token | Grant for `{machineId, cameraId}` plus ICE servers; 404 if not owned, 409 if unavailable. |
| `POST /v1/machines/pair` | pairing code in body, rate-limited | Create the machine; returns `machineId` and the credential (shown once). |
| `POST /v1/machine/token` | machine credential | Machine token, `signalingUrl`, ICE servers; updates `last_seen_at`. |
| `PUT /v1/machine/cameras` | machine token | Report the available cameras; others become unavailable. |
| `GET /healthz` | none | Liveness check. |

Rate limits (per client address, fixed one-minute window): 20 requests for registration, sign-in
and pairing; 60 for refresh and machine tokens; failed pairing attempts are additionally limited to
30 per minute in total.

## 10. Presence and runtime state (decided 2026-12-22)

Durable state (PostgreSQL, through `pi-account-server`): accounts, machines, camera inventory and
availability, ownership, `last_seen_at`.

Runtime state (in memory in `pi-signaling-server`): active WebSocket connections, machine
online/offline status, viewer connections, active stream sessions, routing tables.

Rules:

1. **`pi-signaling-server` is the only authority for "online now".** A machine is online while
   its authenticated streamer connection is open. A clean close is detected immediately; dead
   connections through WebSocket pings every 15 s, offline after 2 missed pongs (about 30-45 s).
2. **Viewers receive presence live over signaling.** After `hello`, a viewer gets the online state
   of every machine of its account, then a message on each change. The machine token's `acc`
   claim tells the signaling server which account a machine belongs to, so no database access is
   needed.
3. **`last_seen_at` is updated by the account server whenever the streamer obtains a machine token**
   (startup, then about every 10 minutes). It is approximate by design; live state always comes
   from signaling. There are no separate heartbeats and no calls from the signaling server to the
   account server.
4. **The camera inventory has one source of truth: `pi-account-server`.** The streamer reports its
   cameras over REST at startup and on every hot-plug change, then sends `inventory.changed` over
   signaling. The signaling server forwards it to the account's connected viewers, which reload the
   inventory over REST. The signaling server never stores camera data.
5. **The viewer combines both sources:** machines and cameras from the account server, online
   state from signaling. Cameras of an offline machine are shown as unavailable. While the viewer's
   own signaling connection is down, presence is shown as unknown, not offline.

Rejected: signaling reporting presence to the account server (needs its own credential and couples
signaling to account server availability); streamer heartbeats to the account server (two
sources of online state that can disagree, extra traffic from the Pi).

A single signaling instance is assumed. Redis or another shared store is introduced only when
multiple signaling instances, shared presence or cross-instance routing become necessary. Do not
add Redis, Kafka, RabbitMQ or another broker in anticipation of scale.

## 11. Security requirements

Security is part of the milestone, not a later hardening step.

- HTTPS and WSS in every deployed environment. Plain HTTP/WS only on a development LAN.
- Passwords hashed with a suitable password-hashing algorithm (section 6.1).
- Machine credentials stored only as hashes on the server; revocable.
- Access tokens, refresh tokens, pairing codes and stream grants expire.
- Rate limiting on authentication and pairing endpoints.
- Ownership validated before a stream grant is issued; grants validated by the signaling server.
- Account credentials are never exposed to the streamer.
- Secrets, tokens and credentials are never logged and never committed.
- WebRTC DTLS/SRTP is never disabled.
- Viewer platform permissions are minimal: no camera or microphone permissions. Cleartext network
  exceptions exist only in debug builds.

## 12. Technology decisions

Choose technologies for the needs of the whole system: cross-platform support, reliable real-time
media, Android/iOS/WebAssembly compatibility, good Linux and Raspberry Pi support, small
operational footprint, maintainability and project health, clean separation of shared and platform
code. Do not choose a technology for popularity alone, and do not assume Android/iOS support implies
WebAssembly support.

### 12.1 Backend

| Concern | Decision |
| --- | --- |
| Shared Go code | `pi-common/` (a Go library module, not an application): `auth` (token signing and verification) and `protocol` (signaling and REST message types). The services import it through a `replace` directive, so there is exactly one definition of each wire format (decided 2026-12-22). |
| `pi-signaling-server` | Go, `gorilla/websocket`. |
| `pi-streamer` | Go, Pion WebRTC v3, V4L2 capture through `github.com/blackjack/webcam`, hardware H.264 encoder (no ffmpeg in the media path). Audio: ALSA `libasound` and `libopus` through cgo (section 8.4). Cross-compiled for Raspberry Pi (`GOARM=6` and arm64) with `zig cc`. |
| `pi-account-server` | Go (decided 2026-12-22): standard `net/http` router (no web framework), `pgx/v5` with plain SQL (no ORM), `goose` SQL migrations in the repository, Argon2id from `golang.org/x/crypto/argon2`, `github.com/golang-jwt/jwt/v5` with Ed25519 (token format: section 6.3). Tests with the standard Go tooling; database tests against a real PostgreSQL. Same `Makefile`, `scripts/` and systemd model as the other Go services. Rationale: one backend toolchain, single static binary with a small footprint, token verification code shared with `pi-signaling-server`. Rejected: Kotlin/Ktor (JVM footprint, second backend toolchain, little gain from model sharing), Node or Python (third language and runtime). |
| Database | PostgreSQL. |
| Tokens | JWT with Ed25519 (EdDSA) via `github.com/golang-jwt/jwt/v5`, see section 6.3. |
| TURN | `coturn`, when needed. |
| Service management on Linux | systemd units installed by each project's `scripts/`. |

### 12.2 `pi-viewer` (Kotlin Multiplatform)

| Concern | Decision |
| --- | --- |
| UI | Compose Multiplatform, shared UI in `commonMain`. Small platform interfaces where sharing is impossible. |
| Async and state | Kotlin Coroutines and Flow. |
| Serialization | kotlinx.serialization with shared message models. |
| HTTP and WebSocket | Ktor Client (OkHttp on Android, Darwin on iOS, JS on wasmJs). Platform WebSocket adapters only if Ktor fails on a target. |
| Dependency wiring | Manual construction, no DI framework. |
| Navigation | State-driven screen switching (sign-in, machines, watch); no navigation library is needed for three screens. |
| Session storage | The refresh token and last email are kept in the platform settings store (SharedPreferences, NSUserDefaults, localStorage). |
| Versions | Gradle version catalog `gradle/libs.versions.toml`. |

WebRTC (fixed decision):

- **Do not use `webrtc-kmp`.** Use platform-native WebRTC behind a small shared Kotlin interface
  (`WebRtcEngine`). Common code never exposes platform WebRTC types.
- **Do not build libwebrtc from source.** Use the maintained prebuilt Google libwebrtc builds from
  `webrtc-sdk` (Google's own mobile binaries are abandoned).
- Android: `io.github.webrtc-sdk:android` (`org.webrtc` API), native `SurfaceViewRenderer`.
- iOS: `WebRTC.xcframework` from `https://github.com/webrtc-sdk/Specs.git` (Objective-C `RTC*`
  API), native `RTCMTLVideoView`. Same libwebrtc version as Android, pinned once in the version
  catalog (`webrtc`). Integration "option B": Kotlin code in `iosMain` through cinterop, using
  Kotlin's `swiftPMDependencies` import. The Kotlin-generated SwiftPM linkage package is added to
  the Xcode project once with `./gradlew :shared:integrateLinkagePackage` and committed; WebRTC is
  never added to the Xcode project by hand. The Xcode project builds the framework with
  `embedAndSignAppleFrameworkForXcode`. No CocoaPods.
  - Fallback "option C" if SwiftPM import blocks the milestone: a Gradle task downloads and
    verifies the pinned xcframework, a `.def` file drives cinterop, Xcode embeds the same
    framework. The Kotlin WebRTC code must not change.
  - "Option A" (a Swift implementation) is rejected: it duplicates WebRTC logic in two languages.
- WebAssembly: the browser's `RTCPeerConnection`, `MediaStream` and an HTML `<video>` element
  through Kotlin/Wasm JS interop, isolated in `wasmJsMain`. Never compile mobile WebRTC SDKs to
  Wasm.

Viewer architecture: keep these concerns separate: signaling WebSocket lifecycle, WebRTC peer
lifecycle, SDP/ICE exchange, remote track handling, platform video rendering, UI state. Compose
screens contain no protocol logic. Platform-independent, unit-tested classes: `AuthManager`
(tokens, refresh, persistence), `LiveConnection` (the single v1 signaling connection: hello,
presence, token refresh, routing, reconnect with backoff), `StreamSession` (one camera stream) and
`AppViewModel` (screen state). Packages: `api`, `auth`, `signaling`, `presentation`, `webrtc`,
`ui`, `platform`.

## 13. Configuration and environments

### 13.1 Machines and roles (decided 2026-12-22)

**RP1 is the single runtime machine for now.** Every project service runs and is deployed there:
`pi-streamer`, `pi-signaling-server`, `pi-account-server`, PostgreSQL, coturn, Caddy and the
built web viewer. Later, the backend services move to a public VPS (section 14).

The development machine (the Mac) runs **no project service**. It is used only to:

- compile and cross-compile (Go for RP1, the KMP viewer for all targets);
- run build-time unit tests that need no service (`go test` without a database,
  `./gradlew :shared:allTests`);
- deploy to RP1 over ssh;
- host viewer test clients: Android emulator, iOS simulator and a browser, including the
  interim web viewer dev server (section 13.2).

Go tests that need PostgreSQL are cross-compiled (`go test -c`) and executed on RP1 against a
separate test database.

### 13.2 Development settings (LAN)

| Setting | Value |
| --- | --- |
| Account server | On RP1, `http://<rp1-address>:8090` (until Caddy fronts it) |
| Signaling server | On RP1, `ws://<rp1-address>:8080/v1/ws`; clients get this URL from the account server |
| Web viewer | Interim (decided 2026-12-22): run with the Gradle dev server on the development machine (`wasmJsBrowserDevelopmentRun`, port 8081) for testing. Web viewer deployment is decided later. |
| ICE | `stun:stun.l.google.com:19302`, no TURN on the LAN |
| Shared script defaults | `config/development.sh` |

- Server address (decided 2026-12-22): the viewer has no server field on any target. It uses the
  build-time Gradle property `pistream.accountServer` in `pi-viewer/gradle.properties` (currently
  `http://192.168.0.213:8090`, RP1), generated into common code as `ViewerConfig`; override it with
  `-Ppistream.accountServer=...` without code changes. The signaling URL and ICE servers come from
  the account server.
- `localhost` on a phone, emulator or simulator is that device, not RP1.

### 13.3 Platform settings

- Android: permissions `INTERNET`, `ACCESS_NETWORK_STATE`, `ACCESS_LOCAL_NETWORK`. Android 17
  (API 37) blocks LAN sockets until the runtime permission `ACCESS_LOCAL_NETWORK` ("Nearby
  devices") is granted; the viewer requests it at startup, before any network access. Cleartext `ws://` only through a
  debug-only `network_security_config.xml`; release builds keep cleartext disabled. Never request
  `CAMERA` or `RECORD_AUDIO`.
- iOS: deployment target 18.5 (Xcode project and `swiftPMDependencies.iosMinimumDeploymentTarget`;
  Compose's bundled ICU object is built for 18.5). `NSLocalNetworkUsageDescription` is required.
  Plain `ws://` to IP addresses needs no ATS exception; add a narrow exception only for a
  development hostname. No `NSCameraUsageDescription`/`NSMicrophoneUsageDescription`.
- Browser: served by RP1, over HTTPS once the domain exists, plain HTTP on the LAN until then
  (`RTCPeerConnection` does not require a secure context; the viewer uses no capture APIs).
  Handle autoplay restrictions (muted autoplay, explicit unmute for audio, section 8.4).

### 13.4 Deployed environments

HTTPS and WSS only, public account and signaling endpoints, TURN available, secrets supplied by the
environment (never in the repository). Hosting: section 14.

## 14. Deployment

Current (decided 2026-12-22): all services are deployed to RP1 as systemd services and nothing runs
on the development machine (section 13.1). There is no separate development launcher (the former
`run-servers.sh` and the `run-locally.sh` scripts are retired).

- `pi-account-server`, `pi-signaling-server` and `pi-streamer` run on RP1 as systemd services
  (`/opt/pi-stream/bin`, configuration and keys in `/etc/pi-stream/`, machine credential in
  `/var/lib/pi-stream/`, logs in the journal), see the `docs/SERVICE_ARCHITECTURE.md` of each
  application. Install scripts restart the service, so a redeployed binary always takes effect.
- Script contract: every application provides standalone operational scripts in its own
  `scripts/` directory, runnable from the repository checkout and using the shared defaults in
  `config/development.sh`:
  - `scripts/build.sh` - run build-time tests and cross-compile.
  - `scripts/install-service.sh` - install and enable the application's systemd service, using
    `build.sh`.
  - `scripts/uninstall-service.sh` - remove only that application's service.
  - Application-specific extras: `pi-account-server/scripts/test-on-pi.sh` (tests including the
    PostgreSQL tests, run on RP1), `pi-streamer/scripts/pair.sh` (pair RP1 with an account).

  Project-specific installation logic never lives only in the repository-level `scripts/`
  directory. Root-level scripts are orchestration only: `scripts/install-services.sh` installs
  account server, signaling server and streamer in this order (the account server creates the
  database and the token keys the signaling server needs); `scripts/uninstall-services.sh`
  removes them in reverse order.

Backend hosting (decided 2026-12-22, revised the same day): **everything runs on the reference
Pi 1 (RP1) for now**, a VPS later if the project continues. RP1 runs the camera streamer and the
whole backend.

1. RP1 (Raspberry Pi 1 Model B, Raspbian 13 armv6l, 364 MB RAM, 15 GB SD card) runs
   `pi-streamer`, `pi-account-server` and `pi-signaling-server` as systemd services, plus
   PostgreSQL 17, coturn and Caddy from Raspbian packages (not Docker), so a later move to a VPS
   repeats the same procedure.
2. Public access: a domain provided by the project owner (to be supplied, written `<domain>`
   below); the home router forwards to RP1: TCP 80 and 443 (Caddy), TCP and UDP 3478 (TURN), UDP
   49160-49200 (TURN relay range). If the public IPv4 address is dynamic, a DNS updater on RP1
   keeps the records current. LAN clients may need the LAN address instead of `<domain>` if the
   router does not support NAT loopback.
3. Caddy terminates TLS with Let's Encrypt certificates for `api.<domain>` (account server) and
   `signal.<domain>` (signaling server). The Go services then listen on localhost only; until the
   domain exists they listen on the LAN directly (ports 8090 and 8080). The streamer reaches the
   account server through `127.0.0.1` and the signaling server through the URL the account
   server hands out.
4. coturn with time-limited credentials (section 8.2), listening on 3478 with the relay range
   above.
5. Firewall on RP1: only 22, 80, 443, 3478 (TCP and UDP) and the relay range are reachable from
   outside.
6. Resource budget (RP1 is single-core with 258 MB available before the backend):
   - PostgreSQL tuned for a small host (for example `shared_buffers` 16 MB,
     `max_connections` 10, no parallel workers).
   - Argon2id parameters fitted to the host (section 6.1).
   - The steady-state CPU and memory of all services together with one streaming session, and
     the cost of a login, a TLS handshake and a TURN-relayed session, are measured on RP1 and
     recorded here. Video must stay at its configured frame rate without dropped frames.
   - Measured 2026-12-22 (without Caddy and coturn, which are not installed yet): installing the
     account server and PostgreSQL added about 36 MB; about 220 MB remain available. Streaming
     costs are listed in section 8.3, sign-in costs in section 6.1. TLS handshakes and relayed
     sessions are not measured yet.
7. Storage and backups: the database lives on the SD card (low write volume). A nightly
   `pg_dump` is kept on RP1 for 7 days (`pi-stream-db-backup.timer`) and should be copied to
   another machine, because an SD card failure would lose both the database and local backups. The
   off-device copy is not set up yet (no second machine has been chosen).
8. Deployment uses the applications' own `scripts/install-service.sh` with the target host
   variable `PI_SSH` (default RP1, `config/development.sh`), so the same scripts serve a later VPS.
   The deploy user has passwordless `sudo` (true on RP1). The account server runs with `Nice=10`
   so that streaming keeps priority over password hashing.
9. Later move to a VPS: install with the same scripts, `pg_dump`/restore, switch DNS. The
   signaling server then leaves RP1 and the streamer connects to `signal.<domain>`.

Rejected for now: a VPS (running cost before the project has proven itself); managed platforms
(poor support for TURN's UDP port ranges, which would require a VPS anyway); Tailscale Funnel
(HTTPS only, no TURN over UDP); `rpi5` as backend host (decided against by the project owner);
running services on the development machine (RP1 is the single runtime machine).
Production deployment automation and cloud infrastructure are not
part of the milestone beyond what is needed to run the system end to end.

## 15. Current implementation baseline

Implemented and verified on 2026-12-22 (RP1, development LAN; details and measurements in the
referenced sections):

- `pi-account-server`: accounts, sessions with rotating refresh tokens and reuse detection,
  pairing, machine tokens, camera inventory, stream grants with ICE servers, machine removal with
  revocation, rate limits, PostgreSQL with migrations, nightly local backup. Tests on the
  development machine (in-memory store) and on RP1 (PostgreSQL).
- `pi-signaling-server`: protocol v1 only (hello/auth, presence, addressed stream routing, grant
  checks with single use, token expiry, revocation endpoint, keepalive). v0 removed.
- `pi-streamer`: pairing command, machine tokens refreshed over the open connection, camera
  discovery and inventory reports with hot-plug rescans, one shared capture per camera with a
  queue per session, `-max-sessions`, v1 signaling, sessions that survive signaling loss, quick
  pickup of a new credential after re-pairing. V4L2 hardware H.264, Pion, SPS cropping as before.
- `pi-viewer` (Android emulator, iOS simulator, Chrome): registration, sign-in, session restore,
  sign-out, machines with live presence, camera rename, machine rename and removal, pairing code
  dialog, watching a camera with statistics and event log, automatic signaling reconnect, clear
  `stream.end` reasons (for example "The machine is busy").
- End to end: two viewers on one camera (iOS and browser, 30 fps each, one capture), the session
  limit (`busy`), streamer and signaling restarts, machine removal and re-pairing.

Not yet implemented: audio (deferred, section 18), Caddy/HTTPS/WSS, coturn (pending domain and
port forwarding), off-device backups, web viewer deployment, per-camera encoder settings (the
encoder flags apply to all cameras).

Known limitations:

- No TLS yet: on the LAN the account server and signaling run over plain HTTP/WS until Caddy and
  the domain exist (section 14). This is the development configuration of section 11.
- The refresh token is stored in the platform's plain settings store, not in Keychain/Keystore.
- Several browser tabs share one stored session; if two tabs refresh within the same moment, the
  refresh-token reuse detection signs both out.
- Re-attaching signaling to a running stream after a reconnect is not supported (spec 9.2 rule 4).
- Only one camera exists on RP1, so watching two cameras of one machine is unverified.
- A viewer on another network is unverified (needs the domain, port forwarding and TURN).
- The Android emulator shows 20-26 fps (software H.264 decoder of the emulator; the streamer sends
  30 fps without drops). An emulator that has run for a long time degrades until the app hits an
  ANR on startup; a cold boot fixes it.
- Chrome reports a rare short hitch (`freezeCount` about 1 per 1-2 min, about 200 ms) caused by
  scheduling jitter on the single-core Raspberry Pi 1.
- pi-viewer has been tested only on the Android emulator and the iOS simulator.
- The web viewer runs from the Gradle dev server on the development machine; its deployment is not
  decided yet (section 13.2).

Evolve from this baseline incrementally: keep the end-to-end stream working at every step, and
replace a component when a simpler or more suitable design is justified, not merely for
compatibility.

## 16. The milestone and acceptance criteria

There is exactly one milestone: **the first usable end-to-end streaming ecosystem.** Work is
organized into tasks and technical checkpoints inside it; do not create additional milestones or
expand the scope into unrelated features.

The milestone is complete only when all criteria are verified. Anything that cannot be verified
(missing hardware, devices, network) is reported as unverified, and the milestone is not claimed
complete.

Accounts and pairing:

- [x] `pi-account-server` runs with PostgreSQL and versioned migrations.
- [x] A user can register, sign in, refresh the session and sign out from all three viewer targets
      (registration verified through the API and in the browser UI; sign-in and sign-out on all three).
- [x] A user can pair a machine with a single-use pairing code; the streamer stores only its
      machine credential.
- [x] A user can rename and remove machines; removal revokes the credential and disconnects the
      streamer.

Inventory and presence:

- [x] The streamer discovers its cameras and reports them; cameras keep their logical IDs across
      disconnects and reboots.
- [x] The viewer shows machines with online/offline status and cameras with availability, and
      lets the owner rename cameras.

Streaming:

- [x] Stream grants are issued only for owned cameras and verified by the signaling server; an
      unauthorized request is rejected with a visible error (automated tests; the UI shows the
      `stream.end` reason).
- [x] Live video plays on Android, iOS and Wasm (emulator, simulator, Chrome).
- [ ] Live audio plays on Android, iOS and Wasm (implementation deferred, see section 18).
- [x] Two viewers can watch the same camera at once, with a single capture pipeline.
- [x] The maximum number of concurrent sessions on the reference Pi 1 is measured and recorded
      (section 8.3).
- [ ] The resource budget of RP1 with the full backend is measured and recorded, and video keeps
      its frame rate while the backend serves logins and streams (section 14).
- [ ] Two cameras of one machine can be watched independently.
- [ ] A viewer on a different network than the machine can connect (STUN or TURN).
- [x] Stopping a stream releases the WebRTC session and, when unused, the capture device.
- [x] Viewer and streamer recover from network loss and server restarts (basic connection
      recovery), and viewers see when a machine or camera becomes unavailable.

Quality:

- [ ] Security requirements of section 11 are met.
- [x] Connection failures show actionable diagnostics.
- [x] All Go tests, `./gradlew :shared:allTests`, Android, iOS and Wasm builds pass.
- [ ] Documentation explains how to set up, run and test the full system on all targets.
- [ ] iOS is verified on a real device (currently only the simulator is used; until a device test
      is done this criterion is reported as unverified).

## 17. Testing and verification

- Go: `make test` in each Go project on the development machine (tests without services; the
  account server API flow runs against an in-memory store). `pi-account-server/scripts/test-on-pi.sh`
  runs all account server tests on RP1, including the same API flow against PostgreSQL.
- Viewer: `./gradlew :shared:allTests` runs `commonTest` on Android host, iOS simulator and wasmJs
  (headless Chrome).
- End to end, for each viewer target independently: real camera on the reference Pi, real
  signaling server, real viewer. Measure, do not assume: decoded frames must grow by about the
  capture frame rate per second, with near-zero packet loss and freezes. Also test streamer
  restart, viewer disconnect/reconnect, page reload, signaling server restart, machine removal and
  re-pairing, a second viewer, the session limit, and (for the milestone) a remote network.

## 18. Open decisions

These must be decided explicitly (with trade-offs, preferring the smallest viable option). When
a decision is made, record it in the section it affects (with date and rationale) and remove it
from this list:

1. Audio verification hardware: the reference Pi 1 (RP1) has no audio capture device and none can
   be attached for now. Audio stays in the milestone as specified in section 8.4, but its
   implementation is deferred (decided 2026-12-22) and the audio acceptance criterion is
   unverified until this is resolved. Option noted for later: the kernel's virtual loopback card `snd-aloop` (available on RP1) allows an
   end-to-end check without a microphone.
2. Pending inputs for hosting (section 14): the domain name and router port forwarding to RP1.

## 19. Out of scope

Not part of the milestone unless a concrete requirement appears: recording and media storage,
viewer-side camera or microphone use, organizations, sharing cameras with other accounts, roles and
permissions, stream discovery beyond the user's own inventory, desktop clients, analytics and
advanced monitoring, background streaming guarantees on mobile, distributed signaling and message
brokers, production deployment automation beyond what is required to run the system.
