package com.pistream.viewer.presentation

import com.pistream.viewer.webrtc.InboundVideoStats
import com.pistream.viewer.webrtc.RemoteVideoTrack

enum class StreamStatus(val label: String) {
    Idle("Not watching"),
    RequestingAccess("Requesting access"),
    WaitingForOffer("Waiting for the camera"),
    Negotiating("Negotiating WebRTC"),
    ConnectingMedia("Connecting media"),
    Connected("Live"),
    Interrupted("Media interrupted, recovering"),
    Ended("Ended"),
    Failed("Failed"),
    ;

    /** True while the stream is being set up or running (Stop is available). */
    val isActive: Boolean get() = this != Idle && this != Ended && this != Failed
}

data class VideoStats(
    val width: Int,
    val height: Int,
    val framesPerSecond: Double?,
    val framesDecoded: Long,
    val packetsLost: Long,
)

data class StreamState(
    val status: StreamStatus = StreamStatus.Idle,
    /** Remote video from the machine's camera; null until the track arrives. */
    val video: RemoteVideoTrack? = null,
    val stats: VideoStats? = null,
    /** Last error shown to the user. */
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
