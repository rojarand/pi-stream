package com.pistream.viewer

import com.pistream.viewer.api.AccountApi
import com.pistream.viewer.api.AccountApiException
import com.pistream.viewer.api.Machine
import com.pistream.viewer.api.PairingCode
import com.pistream.viewer.api.SessionResponse
import com.pistream.viewer.api.StreamGrant
import com.pistream.viewer.platform.SettingsStore
import com.pistream.viewer.signaling.Envelope
import com.pistream.viewer.signaling.IceCandidate
import com.pistream.viewer.signaling.SessionDescription
import com.pistream.viewer.signaling.SignalingChannel
import com.pistream.viewer.signaling.SignalingConnector
import com.pistream.viewer.webrtc.IceServer
import com.pistream.viewer.webrtc.InboundVideoStats
import com.pistream.viewer.webrtc.PeerEvent
import com.pistream.viewer.webrtc.PeerSession
import com.pistream.viewer.webrtc.RemoteVideoTrack
import com.pistream.viewer.webrtc.WebRtcEngine
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.channels.Channel
import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.flow.consumeAsFlow
import kotlinx.coroutines.flow.receiveAsFlow

class MapSettings : SettingsStore {
    val values = mutableMapOf<String, String>()
    override fun load(key: String): String? = values[key]
    override fun save(key: String, value: String) {
        values[key] = value
    }
}

class FakeAccountApi : AccountApi {
    var sessions = 0
    var refreshes = 0
    var refreshFails: AccountApiException? = null
    var expiresAt = "2030-01-01T00:00:00Z"
    var grantResult: () -> StreamGrant = { StreamGrant("grant-1", "2030-01-01T00:00:00Z", listOf(IceServer(listOf("turn:t"), "u", "c"))) }
    val calls = mutableListOf<String>()

    private fun session(): SessionResponse {
        sessions++
        return SessionResponse("acc-1", "a@example.com", "access-$sessions", expiresAt, "refresh-$sessions", "ws://signal/v1/ws")
    }

    override suspend fun register(email: String, password: String) {
        calls += "register $email"
    }

    override suspend fun signIn(email: String, password: String): SessionResponse {
        calls += "signIn $email"
        if (password == "wrong") throw AccountApiException(401, "invalid_credentials", "wrong email or password")
        return session()
    }

    override suspend fun refresh(refreshToken: String): SessionResponse {
        calls += "refresh $refreshToken"
        refreshFails?.let { throw it }
        refreshes++
        return session()
    }

    override suspend fun signOut(accessToken: String) {
        calls += "signOut $accessToken"
    }

    override suspend fun machines(accessToken: String): List<Machine> = emptyList()
    override suspend fun renameMachine(accessToken: String, machineId: String, name: String) = Unit
    override suspend fun removeMachine(accessToken: String, machineId: String) = Unit
    override suspend fun renameCamera(accessToken: String, cameraId: String, name: String) = Unit
    override suspend fun createPairingCode(accessToken: String) = PairingCode("ABCD-EFGH", "2030-01-01T00:00:00Z")
    override suspend fun createStreamGrant(accessToken: String, machineId: String, cameraId: String): StreamGrant {
        calls += "grant $machineId $cameraId"
        return grantResult()
    }
}

class FakeSignalingConnector : SignalingConnector {
    val channels = mutableListOf<FakeSignalingChannel>()
    val urls = mutableListOf<String>()
    var failNext: Exception? = null

    override suspend fun connect(url: String): SignalingChannel {
        urls += url
        failNext?.let {
            failNext = null
            throw it
        }
        return FakeSignalingChannel().also { channels += it }
    }

    override fun close() = Unit
}

class FakeSignalingChannel : SignalingChannel {
    val incoming = Channel<Envelope>(Channel.UNLIMITED)
    val sent = mutableListOf<Envelope>()
    val closeCode = CompletableDeferred<Int?>()
    var closed = false

    override val messages: Flow<Envelope> = incoming.consumeAsFlow()

    override suspend fun send(message: Envelope) {
        if (closed) throw IllegalStateException("closed")
        sent += message
    }

    override suspend fun closeCode(): Int? = if (closeCode.isCompleted) closeCode.await() else null

    override suspend fun close() {
        closed = true
    }

    /** Simulates the server closing the connection. */
    fun serverClose(code: Int? = null) {
        closeCode.complete(code)
        incoming.close()
    }
}

class FakeWebRtcEngine : WebRtcEngine {
    val sessions = mutableListOf<FakePeerSession>()
    var iceServers: List<IceServer> = emptyList()

    override fun createPeerSession(iceServers: List<IceServer>): PeerSession {
        this.iceServers = iceServers
        return FakePeerSession().also { sessions += it }
    }
}

object FakeTrack : RemoteVideoTrack

class FakePeerSession : PeerSession {
    val eventChannel = Channel<PeerEvent>(Channel.UNLIMITED)
    override val events: Flow<PeerEvent> = eventChannel.receiveAsFlow()
    var acceptedOffer: SessionDescription? = null
    val remoteCandidates = mutableListOf<IceCandidate>()
    var stats: InboundVideoStats? = null
    var closed = false

    override suspend fun acceptOffer(offer: SessionDescription): SessionDescription {
        acceptedOffer = offer
        return SessionDescription("answer", "answer-to-${offer.sdp}")
    }

    override suspend fun addRemoteCandidate(candidate: IceCandidate) {
        remoteCandidates += candidate
    }

    override suspend fun inboundVideoStats(): InboundVideoStats? = stats

    override fun close() {
        closed = true
        eventChannel.close()
    }
}
