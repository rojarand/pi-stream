package com.pistream.viewer.webrtc

import android.content.Context
import com.pistream.viewer.signaling.IceCandidate
import com.pistream.viewer.signaling.SessionDescription
import kotlinx.coroutines.channels.Channel
import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.flow.receiveAsFlow
import kotlinx.coroutines.suspendCancellableCoroutine
import org.webrtc.AddIceObserver
import org.webrtc.DataChannel
import org.webrtc.DefaultVideoDecoderFactory
import org.webrtc.DefaultVideoEncoderFactory
import org.webrtc.EglBase
import org.webrtc.MediaConstraints
import org.webrtc.MediaStream
import org.webrtc.PeerConnection
import org.webrtc.PeerConnectionFactory
import org.webrtc.RtpReceiver
import org.webrtc.RtpTransceiver
import org.webrtc.SdpObserver
import org.webrtc.VideoSink
import org.webrtc.VideoTrack
import kotlin.coroutines.resume
import kotlin.coroutines.resumeWithException
import org.webrtc.IceCandidate as RtcIceCandidate
import org.webrtc.SessionDescription as RtcSessionDescription

/** Google's libwebrtc (`org.webrtc`). One instance per process: the factory is initialized once. */
class AndroidWebRtcEngine private constructor(context: Context) : WebRtcEngine {

    internal val eglBase: EglBase = EglBase.create()

    private val factory: PeerConnectionFactory

    init {
        PeerConnectionFactory.initialize(
            PeerConnectionFactory.InitializationOptions.builder(context.applicationContext)
                .createInitializationOptions(),
        )
        factory = PeerConnectionFactory.builder()
            .setVideoDecoderFactory(DefaultVideoDecoderFactory(eglBase.eglBaseContext))
            .setVideoEncoderFactory(DefaultVideoEncoderFactory(eglBase.eglBaseContext, true, true))
            .createPeerConnectionFactory()
    }

    override fun createPeerSession(iceServers: List<IceServer>): PeerSession =
        AndroidPeerSession(factory, iceServers, eglBase.eglBaseContext)

    companion object {
        @Volatile
        private var instance: AndroidWebRtcEngine? = null

        fun get(context: Context): AndroidWebRtcEngine =
            instance ?: synchronized(this) {
                instance ?: AndroidWebRtcEngine(context.applicationContext).also { instance = it }
            }
    }
}

/** Remote video track plus the EGL context its renderer must share. */
class AndroidRemoteVideoTrack internal constructor(
    private val track: VideoTrack,
    internal val eglContext: EglBase.Context,
) : RemoteVideoTrack {
    private val sinks = mutableSetOf<VideoSink>()
    private var released = false

    @Synchronized
    internal fun addSink(sink: VideoSink) {
        if (!released && sinks.add(sink)) track.addSink(sink)
    }

    @Synchronized
    internal fun removeSink(sink: VideoSink) {
        if (sinks.remove(sink) && !released) track.removeSink(sink)
    }

    /** Detaches all renderers before the peer connection disposes the native track. */
    @Synchronized
    internal fun release() {
        if (released) return
        sinks.forEach(track::removeSink)
        sinks.clear()
        released = true
    }
}

private class AndroidPeerSession(
    factory: PeerConnectionFactory,
    iceServers: List<IceServer>,
    private val eglContext: EglBase.Context,
) : PeerSession {

    private val eventChannel = Channel<PeerEvent>(Channel.UNLIMITED)
    override val events: Flow<PeerEvent> = eventChannel.receiveAsFlow()

    private val remoteTracks = mutableListOf<AndroidRemoteVideoTrack>()
    private var closed = false

    private val observer = object : PeerConnection.Observer {
        override fun onIceCandidate(candidate: RtcIceCandidate) {
            eventChannel.trySend(
                PeerEvent.LocalCandidate(IceCandidate(candidate.sdp, candidate.sdpMid, candidate.sdpMLineIndex)),
            )
        }

        override fun onConnectionChange(newState: PeerConnection.PeerConnectionState) {
            eventChannel.trySend(PeerEvent.StateChanged(newState.toCommon()))
        }

        override fun onTrack(transceiver: RtpTransceiver) {
            val track = transceiver.receiver.track() as? VideoTrack ?: return
            val remote = AndroidRemoteVideoTrack(track, eglContext)
            synchronized(remoteTracks) { remoteTracks += remote }
            eventChannel.trySend(PeerEvent.RemoteVideo(remote))
        }

        override fun onSignalingChange(state: PeerConnection.SignalingState) = Unit
        override fun onIceConnectionChange(state: PeerConnection.IceConnectionState) = Unit
        override fun onIceConnectionReceivingChange(receiving: Boolean) = Unit
        override fun onIceGatheringChange(state: PeerConnection.IceGatheringState) = Unit
        override fun onIceCandidatesRemoved(candidates: Array<out RtcIceCandidate>) = Unit
        override fun onAddStream(stream: MediaStream) = Unit
        override fun onRemoveStream(stream: MediaStream) = Unit
        override fun onDataChannel(channel: DataChannel) = Unit
        override fun onRenegotiationNeeded() = Unit
        override fun onAddTrack(receiver: RtpReceiver, streams: Array<out MediaStream>) = Unit
    }

    private val peerConnection: PeerConnection = run {
        val config = PeerConnection.RTCConfiguration(
            iceServers.map { server ->
                PeerConnection.IceServer.builder(server.urls)
                    .apply {
                        server.username?.let { setUsername(it) }
                        server.credential?.let { setPassword(it) }
                    }
                    .createIceServer()
            },
        ).apply {
            sdpSemantics = PeerConnection.SdpSemantics.UNIFIED_PLAN
        }
        factory.createPeerConnection(config, observer)
            ?: throw IllegalStateException("PeerConnectionFactory returned no peer connection")
    }

    override suspend fun acceptOffer(offer: SessionDescription): SessionDescription {
        setDescription(local = false, RtcSessionDescription(RtcSessionDescription.Type.OFFER, offer.sdp))
        val answer = suspendCancellableCoroutine { continuation ->
            peerConnection.createAnswer(
                object : SdpObserverAdapter() {
                    override fun onCreateSuccess(description: RtcSessionDescription) = continuation.resume(description)
                    override fun onCreateFailure(error: String?) =
                        continuation.resumeWithException(IllegalStateException("createAnswer: $error"))
                },
                MediaConstraints(),
            )
        }
        setDescription(local = true, answer)
        return SessionDescription(type = "answer", sdp = answer.description)
    }

    private suspend fun setDescription(local: Boolean, description: RtcSessionDescription) =
        suspendCancellableCoroutine { continuation ->
            val observer = object : SdpObserverAdapter() {
                override fun onSetSuccess() = continuation.resume(Unit)
                override fun onSetFailure(error: String?) {
                    val which = if (local) "setLocalDescription" else "setRemoteDescription"
                    continuation.resumeWithException(IllegalStateException("$which: $error"))
                }
            }
            if (local) {
                peerConnection.setLocalDescription(observer, description)
            } else {
                peerConnection.setRemoteDescription(observer, description)
            }
        }

    override suspend fun addRemoteCandidate(candidate: IceCandidate) =
        suspendCancellableCoroutine { continuation ->
            peerConnection.addIceCandidate(
                RtcIceCandidate(candidate.sdpMid ?: "", candidate.sdpMLineIndex ?: 0, candidate.candidate),
                object : AddIceObserver {
                    override fun onAddSuccess() = continuation.resume(Unit)
                    override fun onAddFailure(error: String?) =
                        continuation.resumeWithException(IllegalStateException("addIceCandidate: $error"))
                },
            )
        }

    override suspend fun inboundVideoStats(): InboundVideoStats? =
        suspendCancellableCoroutine { continuation ->
            peerConnection.getStats { report ->
                val inbound = report.statsMap.values.firstOrNull {
                    it.type == "inbound-rtp" && it.members["kind"] == "video"
                }
                continuation.resume(
                    inbound?.members?.let { members ->
                        InboundVideoStats(
                            framesDecoded = members.long("framesDecoded"),
                            frameWidth = members.long("frameWidth").toInt(),
                            frameHeight = members.long("frameHeight").toInt(),
                            packetsLost = members.long("packetsLost"),
                            freezeCount = (members["freezeCount"] as? Number)?.toLong(),
                        )
                    },
                )
            }
        }

    @Synchronized
    override fun close() {
        if (closed) return
        closed = true
        eventChannel.close()
        synchronized(remoteTracks) {
            remoteTracks.forEach(AndroidRemoteVideoTrack::release)
            remoteTracks.clear()
        }
        // dispose() closes the connection and frees the native tracks.
        peerConnection.dispose()
    }
}

private fun Map<String, Any>.long(key: String): Long = (this[key] as? Number)?.toLong() ?: 0L

private fun PeerConnection.PeerConnectionState.toCommon(): PeerConnectionState = when (this) {
    PeerConnection.PeerConnectionState.NEW -> PeerConnectionState.New
    PeerConnection.PeerConnectionState.CONNECTING -> PeerConnectionState.Connecting
    PeerConnection.PeerConnectionState.CONNECTED -> PeerConnectionState.Connected
    PeerConnection.PeerConnectionState.DISCONNECTED -> PeerConnectionState.Disconnected
    PeerConnection.PeerConnectionState.FAILED -> PeerConnectionState.Failed
    PeerConnection.PeerConnectionState.CLOSED -> PeerConnectionState.Closed
}

private open class SdpObserverAdapter : SdpObserver {
    override fun onCreateSuccess(description: RtcSessionDescription) = Unit
    override fun onSetSuccess() = Unit
    override fun onCreateFailure(error: String?) = Unit
    override fun onSetFailure(error: String?) = Unit
}
