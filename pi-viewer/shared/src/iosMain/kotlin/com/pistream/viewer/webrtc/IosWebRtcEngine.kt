@file:OptIn(ExperimentalForeignApi::class)

package com.pistream.viewer.webrtc

import com.pistream.viewer.signaling.IceCandidate
import com.pistream.viewer.signaling.SessionDescription
import kotlinx.cinterop.ExperimentalForeignApi
import kotlinx.cinterop.ObjCSignatureOverride
import kotlinx.coroutines.channels.Channel
import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.flow.receiveAsFlow
import kotlinx.coroutines.suspendCancellableCoroutine
import platform.Foundation.NSError
import platform.Foundation.NSNumber
import platform.darwin.NSObject
import swiftPMImport.pi.viewer.shared.RTCConfiguration
import swiftPMImport.pi.viewer.shared.RTCDataChannel
import swiftPMImport.pi.viewer.shared.RTCDefaultVideoDecoderFactory
import swiftPMImport.pi.viewer.shared.RTCDefaultVideoEncoderFactory
import swiftPMImport.pi.viewer.shared.RTCIceCandidate
import swiftPMImport.pi.viewer.shared.RTCIceConnectionState
import swiftPMImport.pi.viewer.shared.RTCIceGatheringState
import swiftPMImport.pi.viewer.shared.RTCIceServer
import swiftPMImport.pi.viewer.shared.RTCInitializeSSL
import swiftPMImport.pi.viewer.shared.RTCMediaConstraints
import swiftPMImport.pi.viewer.shared.RTCMediaStream
import swiftPMImport.pi.viewer.shared.RTCPeerConnection
import swiftPMImport.pi.viewer.shared.RTCPeerConnectionDelegateProtocol
import swiftPMImport.pi.viewer.shared.RTCPeerConnectionFactory
import swiftPMImport.pi.viewer.shared.RTCPeerConnectionState
import swiftPMImport.pi.viewer.shared.RTCRtpReceiver
import swiftPMImport.pi.viewer.shared.RTCSdpSemantics
import swiftPMImport.pi.viewer.shared.RTCSdpType
import swiftPMImport.pi.viewer.shared.RTCSessionDescription
import swiftPMImport.pi.viewer.shared.RTCSignalingState
import swiftPMImport.pi.viewer.shared.RTCStatistics
import swiftPMImport.pi.viewer.shared.RTCVideoTrack
import swiftPMImport.pi.viewer.shared.statisticsWithCompletionHandler
import kotlin.coroutines.resume
import kotlin.coroutines.resumeWithException

/** Google's libwebrtc (`WebRTC.xcframework`, Objective-C `RTC*` API) called from Kotlin. */
class IosWebRtcEngine : WebRtcEngine {

    private val factory: RTCPeerConnectionFactory by lazy {
        RTCInitializeSSL()
        RTCPeerConnectionFactory(
            encoderFactory = RTCDefaultVideoEncoderFactory(),
            decoderFactory = RTCDefaultVideoDecoderFactory(),
        )
    }

    override fun createPeerSession(iceServers: List<IceServer>): PeerSession = IosPeerSession(factory, iceServers)
}

/** Remote video track rendered by `RTCMTLVideoView`. */
class IosRemoteVideoTrack internal constructor(internal val track: RTCVideoTrack) : RemoteVideoTrack

private class IosPeerSession(factory: RTCPeerConnectionFactory, iceServers: List<IceServer>) : PeerSession {

    private val eventChannel = Channel<PeerEvent>(Channel.UNLIMITED)
    override val events: Flow<PeerEvent> = eventChannel.receiveAsFlow()

    // Strong reference: RTCPeerConnection keeps only a weak reference to its delegate.
    private val delegate = Delegate(eventChannel)
    private var closed = false

    private val peerConnection: RTCPeerConnection = run {
        val configuration = RTCConfiguration().apply {
            this.iceServers = iceServers.map { server ->
                RTCIceServer(uRLStrings = server.urls, username = server.username, credential = server.credential)
            }
            sdpSemantics = RTCSdpSemantics.RTCSdpSemanticsUnifiedPlan
        }
        factory.peerConnectionWithConfiguration(
            configuration = configuration,
            constraints = RTCMediaConstraints(mandatoryConstraints = null, optionalConstraints = null),
            delegate = delegate,
        ) ?: throw IllegalStateException("RTCPeerConnectionFactory returned no peer connection")
    }

    override suspend fun acceptOffer(offer: SessionDescription): SessionDescription {
        suspendCancellableCoroutine { continuation ->
            peerConnection.setRemoteDescription(RTCSessionDescription(RTCSdpType.RTCSdpTypeOffer, offer.sdp)) { error ->
                continuation.resumeWith(error.toResult("setRemoteDescription"))
            }
        }
        val answer = suspendCancellableCoroutine { continuation ->
            peerConnection.answerForConstraints(RTCMediaConstraints(null, null)) { description, error ->
                when {
                    description != null -> continuation.resume(description)
                    else -> continuation.resumeWithException(IllegalStateException("createAnswer: ${error.describe()}"))
                }
            }
        }
        suspendCancellableCoroutine { continuation ->
            peerConnection.setLocalDescription(answer) { error ->
                continuation.resumeWith(error.toResult("setLocalDescription"))
            }
        }
        return SessionDescription(type = "answer", sdp = answer.sdp)
    }

    override suspend fun addRemoteCandidate(candidate: IceCandidate) =
        suspendCancellableCoroutine { continuation ->
            val rtcCandidate = RTCIceCandidate(
                sdp = candidate.candidate,
                sdpMLineIndex = candidate.sdpMLineIndex ?: 0,
                sdpMid = candidate.sdpMid,
            )
            peerConnection.addIceCandidate(rtcCandidate) { error ->
                continuation.resumeWith(error.toResult("addIceCandidate"))
            }
        }

    override suspend fun inboundVideoStats(): InboundVideoStats? =
        suspendCancellableCoroutine { continuation ->
            peerConnection.statisticsWithCompletionHandler { report ->
                val inbound = report?.statistics?.values
                    ?.filterIsInstance<RTCStatistics>()
                    ?.firstOrNull { it.type == "inbound-rtp" && it.values["kind"] == "video" }
                continuation.resume(
                    inbound?.values?.let { values ->
                        InboundVideoStats(
                            framesDecoded = values.long("framesDecoded"),
                            frameWidth = values.long("frameWidth").toInt(),
                            frameHeight = values.long("frameHeight").toInt(),
                            packetsLost = values.long("packetsLost"),
                            freezeCount = values["freezeCount"]?.let { values.long("freezeCount") },
                        )
                    },
                )
            }
        }

    override fun close() {
        if (closed) return
        closed = true
        eventChannel.close()
        peerConnection.close()
    }

    /** Called on WebRTC's signaling thread; the channel hands events to the main thread. */
    private class Delegate(private val events: Channel<PeerEvent>) : NSObject(), RTCPeerConnectionDelegateProtocol {

        override fun peerConnection(peerConnection: RTCPeerConnection, didGenerateIceCandidate: RTCIceCandidate) {
            events.trySend(
                PeerEvent.LocalCandidate(
                    IceCandidate(
                        candidate = didGenerateIceCandidate.sdp,
                        sdpMid = didGenerateIceCandidate.sdpMid,
                        sdpMLineIndex = didGenerateIceCandidate.sdpMLineIndex,
                    ),
                ),
            )
        }

        override fun peerConnection(peerConnection: RTCPeerConnection, didChangeConnectionState: RTCPeerConnectionState) {
            events.trySend(PeerEvent.StateChanged(didChangeConnectionState.toCommon()))
        }

        override fun peerConnection(peerConnection: RTCPeerConnection, didAddReceiver: RTCRtpReceiver, streams: List<*>) {
            val track = didAddReceiver.track() as? RTCVideoTrack ?: return
            events.trySend(PeerEvent.RemoteVideo(IosRemoteVideoTrack(track)))
        }

        override fun peerConnection(peerConnection: RTCPeerConnection, didChangeSignalingState: RTCSignalingState) = Unit

        @ObjCSignatureOverride
        override fun peerConnection(peerConnection: RTCPeerConnection, didAddStream: RTCMediaStream) = Unit

        @ObjCSignatureOverride
        override fun peerConnection(peerConnection: RTCPeerConnection, didRemoveStream: RTCMediaStream) = Unit

        override fun peerConnectionShouldNegotiate(peerConnection: RTCPeerConnection) = Unit

        @ObjCSignatureOverride
        override fun peerConnection(peerConnection: RTCPeerConnection, didChangeIceConnectionState: RTCIceConnectionState) = Unit

        override fun peerConnection(peerConnection: RTCPeerConnection, didChangeIceGatheringState: RTCIceGatheringState) = Unit

        override fun peerConnection(peerConnection: RTCPeerConnection, didRemoveIceCandidates: List<*>) = Unit

        override fun peerConnection(peerConnection: RTCPeerConnection, didOpenDataChannel: RTCDataChannel) = Unit
    }
}

private fun NSError?.toResult(operation: String): Result<Unit> =
    if (this == null) Result.success(Unit) else Result.failure(IllegalStateException("$operation: ${describe()}"))

private fun NSError?.describe(): String = this?.localizedDescription ?: "unknown error"

private fun Map<Any?, *>.long(key: String): Long = when (val value = this[key]) {
    is Number -> value.toLong()
    is NSNumber -> value.longLongValue
    else -> 0L
}

private fun RTCPeerConnectionState.toCommon(): PeerConnectionState = when (this) {
    RTCPeerConnectionState.RTCPeerConnectionStateNew -> PeerConnectionState.New
    RTCPeerConnectionState.RTCPeerConnectionStateConnecting -> PeerConnectionState.Connecting
    RTCPeerConnectionState.RTCPeerConnectionStateConnected -> PeerConnectionState.Connected
    RTCPeerConnectionState.RTCPeerConnectionStateDisconnected -> PeerConnectionState.Disconnected
    RTCPeerConnectionState.RTCPeerConnectionStateFailed -> PeerConnectionState.Failed
    else -> PeerConnectionState.Closed
}
