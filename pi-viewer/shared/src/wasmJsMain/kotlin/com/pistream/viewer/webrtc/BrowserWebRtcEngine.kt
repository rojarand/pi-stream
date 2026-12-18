@file:OptIn(ExperimentalWasmJsInterop::class)

package com.pistream.viewer.webrtc

import com.pistream.viewer.signaling.IceCandidate
import com.pistream.viewer.signaling.SessionDescription
import com.pistream.viewer.signaling.SignalingJson
import kotlinx.coroutines.await
import kotlinx.coroutines.channels.Channel
import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.flow.receiveAsFlow
import kotlinx.serialization.Serializable
import kotlin.js.ExperimentalWasmJsInterop
import kotlin.js.JsAny
import kotlin.js.JsString
import kotlin.js.Promise

/** The browser's native `RTCPeerConnection`, accessed through Kotlin/Wasm JS interop. */
class BrowserWebRtcEngine : WebRtcEngine {
    override fun createPeerSession(iceServers: List<String>): PeerSession = BrowserPeerSession(iceServers)
}

/** A received `MediaStream`, attached to an HTML `<video>` element by `VideoSurface`. */
class BrowserRemoteVideoTrack internal constructor(internal val stream: MediaStream) : RemoteVideoTrack

external class RTCPeerConnection : JsAny {
    fun close()
}

external class MediaStream : JsAny

private class BrowserPeerSession(iceServers: List<String>) : PeerSession {

    private val eventChannel = Channel<PeerEvent>(Channel.UNLIMITED)
    override val events: Flow<PeerEvent> = eventChannel.receiveAsFlow()
    private var closed = false

    private val peerConnection: RTCPeerConnection =
        newPeerConnection(SignalingJson.encodeToString(RtcConfiguration(listOf(RtcIceServer(iceServers)))))

    init {
        setOnIceCandidate(peerConnection) { candidateJson ->
            val candidate = SignalingJson.decodeFromString(IceCandidate.serializer(), candidateJson)
            eventChannel.trySend(PeerEvent.LocalCandidate(candidate))
        }
        setOnConnectionStateChange(peerConnection) { state ->
            eventChannel.trySend(PeerEvent.StateChanged(state.toPeerConnectionState()))
        }
        setOnVideoTrack(peerConnection) { stream ->
            eventChannel.trySend(PeerEvent.RemoteVideo(BrowserRemoteVideoTrack(stream)))
        }
    }

    override suspend fun acceptOffer(offer: SessionDescription): SessionDescription {
        val answerJson = acceptOffer(peerConnection, offer.sdp).await<JsString>().toString()
        return SignalingJson.decodeFromString(SessionDescription.serializer(), answerJson)
    }

    override suspend fun addRemoteCandidate(candidate: IceCandidate) {
        addIceCandidate(peerConnection, SignalingJson.encodeToString(IceCandidate.serializer(), candidate)).await<JsAny?>()
    }

    override suspend fun inboundVideoStats(): InboundVideoStats? {
        val json = inboundVideoStatsJson(peerConnection).await<JsString?>()?.toString() ?: return null
        return SignalingJson.decodeFromString(BrowserInboundStats.serializer(), json).let {
            InboundVideoStats(
                framesDecoded = it.framesDecoded,
                frameWidth = it.frameWidth,
                frameHeight = it.frameHeight,
                packetsLost = it.packetsLost,
                freezeCount = it.freezeCount,
            )
        }
    }

    override fun close() {
        if (closed) return
        closed = true
        eventChannel.close()
        detachHandlers(peerConnection)
        peerConnection.close()
    }
}

@Serializable
private class RtcConfiguration(val iceServers: List<RtcIceServer>)

@Serializable
private class RtcIceServer(val urls: List<String>)

@Serializable
private class BrowserInboundStats(
    val framesDecoded: Long = 0,
    val frameWidth: Int = 0,
    val frameHeight: Int = 0,
    val packetsLost: Long = 0,
    val freezeCount: Long? = null,
)

private fun String.toPeerConnectionState(): PeerConnectionState = when (this) {
    "new" -> PeerConnectionState.New
    "connecting" -> PeerConnectionState.Connecting
    "connected" -> PeerConnectionState.Connected
    "disconnected" -> PeerConnectionState.Disconnected
    "failed" -> PeerConnectionState.Failed
    else -> PeerConnectionState.Closed
}

// JavaScript glue. Data crosses the boundary as JSON strings, which keeps the interop surface small.

private fun newPeerConnection(configurationJson: String): RTCPeerConnection =
    js("new RTCPeerConnection(JSON.parse(configurationJson))")

private fun setOnIceCandidate(pc: RTCPeerConnection, handler: (String) -> Unit): Unit =
    js("pc.onicecandidate = (e) => { if (e.candidate && e.candidate.candidate) handler(JSON.stringify(e.candidate.toJSON())); }")

private fun setOnConnectionStateChange(pc: RTCPeerConnection, handler: (String) -> Unit): Unit =
    js("pc.onconnectionstatechange = () => handler(pc.connectionState)")

private fun setOnVideoTrack(pc: RTCPeerConnection, handler: (MediaStream) -> Unit): Unit =
    js("pc.ontrack = (e) => { if (e.track.kind === 'video') handler(e.streams && e.streams[0] ? e.streams[0] : new MediaStream([e.track])); }")

private fun detachHandlers(pc: RTCPeerConnection): Unit =
    js("{ pc.onicecandidate = null; pc.onconnectionstatechange = null; pc.ontrack = null; }")

/** setRemoteDescription(offer), createAnswer(), setLocalDescription(answer); resolves to the answer as JSON. */
private fun acceptOffer(pc: RTCPeerConnection, sdp: String): Promise<JsString> =
    js(
        """
        pc.setRemoteDescription({ type: 'offer', sdp: sdp })
            .then(() => pc.createAnswer())
            .then((answer) => pc.setLocalDescription(answer))
            .then(() => JSON.stringify({ type: pc.localDescription.type, sdp: pc.localDescription.sdp }))
        """,
    )

private fun addIceCandidate(pc: RTCPeerConnection, candidateJson: String): Promise<JsAny?> =
    js("pc.addIceCandidate(JSON.parse(candidateJson))")

private fun inboundVideoStatsJson(pc: RTCPeerConnection): Promise<JsString?> =
    js(
        """
        pc.getStats().then((report) => {
            let result = null;
            report.forEach((s) => {
                if (s.type === 'inbound-rtp' && s.kind === 'video') {
                    result = JSON.stringify({
                        framesDecoded: s.framesDecoded || 0,
                        frameWidth: s.frameWidth || 0,
                        frameHeight: s.frameHeight || 0,
                        packetsLost: s.packetsLost || 0,
                        freezeCount: s.freezeCount === undefined ? null : s.freezeCount,
                    });
                }
            });
            return result;
        })
        """,
    )
