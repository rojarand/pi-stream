package com.pistream.viewer.webrtc

import com.pistream.viewer.signaling.IceCandidate
import com.pistream.viewer.signaling.SessionDescription
import kotlinx.coroutines.flow.Flow
import kotlinx.serialization.Serializable

/**
 * Platform WebRTC stack: Google's libwebrtc on Android and iOS, the browser's RTCPeerConnection on
 * wasmJs. Common code never sees platform WebRTC types.
 */
interface WebRtcEngine {
    /** Creates a receive-only peer connection. A new one is needed for every offer. */
    fun createPeerSession(iceServers: List<IceServer>): PeerSession
}

/** `RTCIceServer`: STUN, or TURN with time-limited credentials from pi-account-server. */
@Serializable
data class IceServer(
    val urls: List<String>,
    val username: String? = null,
    val credential: String? = null,
)

/** One viewer-side peer connection, answering a single offer from pi-streamer. */
interface PeerSession {
    /** Platform callbacks, delivered in order. Collect it only once. Completes after [close]. */
    val events: Flow<PeerEvent>

    /** Applies the remote offer, creates the answer, applies it locally and returns it. */
    suspend fun acceptOffer(offer: SessionDescription): SessionDescription

    suspend fun addRemoteCandidate(candidate: IceCandidate)

    /** Current `inbound-rtp` video statistics, or null before media arrives. */
    suspend fun inboundVideoStats(): InboundVideoStats?

    /** Closes the connection and releases native resources. Safe to call more than once. */
    fun close()
}

sealed interface PeerEvent {
    data class LocalCandidate(val candidate: IceCandidate) : PeerEvent
    data class StateChanged(val state: PeerConnectionState) : PeerEvent
    data class RemoteVideo(val track: RemoteVideoTrack) : PeerEvent
}

/** Mirrors `RTCPeerConnectionState`. */
enum class PeerConnectionState { New, Connecting, Connected, Disconnected, Failed, Closed }

/** Platform-specific handle to a received video track, rendered by `VideoSurface`. */
interface RemoteVideoTrack

data class InboundVideoStats(
    val framesDecoded: Long,
    val frameWidth: Int,
    val frameHeight: Int,
    val packetsLost: Long,
    val freezeCount: Long? = null,
)

/** Used when the account server sends no ICE servers. */
val DEFAULT_ICE_SERVERS: List<IceServer> = listOf(IceServer(listOf("stun:stun.l.google.com:19302")))
