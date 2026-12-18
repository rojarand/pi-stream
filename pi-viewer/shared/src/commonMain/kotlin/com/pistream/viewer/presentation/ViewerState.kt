package com.pistream.viewer.presentation

import com.pistream.viewer.webrtc.InboundVideoStats
import com.pistream.viewer.webrtc.RemoteVideoTrack

enum class ConnectionStatus(val label: String) {
    Disconnected("Disconnected"),
    ConnectingSignaling("Connecting to signaling server"),
    WaitingForOffer("Joined room, waiting for the streamer"),
    Negotiating("Negotiating WebRTC"),
    ConnectingMedia("Connecting media"),
    Connected("Connected"),
    Interrupted("Media interrupted, recovering"),
    Failed("Failed"),
    ;

    /** True while a connection attempt or session is running (Disconnect is available). */
    val isActive: Boolean get() = this != Disconnected && this != Failed
}

data class VideoStats(
    val width: Int,
    val height: Int,
    val framesPerSecond: Double?,
    val framesDecoded: Long,
    val packetsLost: Long,
)

data class ViewerState(
    val status: ConnectionStatus = ConnectionStatus.Disconnected,
    /** Remote video from the Linux device's camera; null until the track arrives. */
    val video: RemoteVideoTrack? = null,
    val stats: VideoStats? = null,
    /** Last error shown to the user. Cleared on the next connect. */
    val error: String? = null,
    val log: List<String> = emptyList(),
)

internal fun videoStatsOf(current: InboundVideoStats, previous: InboundVideoStats?, elapsedSeconds: Double?): VideoStats {
    val fps = if (previous != null && elapsedSeconds != null && elapsedSeconds > 0.0) {
        ((current.framesDecoded - previous.framesDecoded).coerceAtLeast(0)) / elapsedSeconds
    } else {
        null
    }
    return VideoStats(
        width = current.frameWidth,
        height = current.frameHeight,
        framesPerSecond = fps,
        framesDecoded = current.framesDecoded,
        packetsLost = current.packetsLost,
    )
}
