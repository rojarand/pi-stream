package com.pistream.viewer.presentation

import com.pistream.viewer.signaling.IceCandidate
import com.pistream.viewer.signaling.SessionDescription
import com.pistream.viewer.signaling.SignalMessage
import com.pistream.viewer.signaling.SignalingChannel
import com.pistream.viewer.signaling.SignalingConnector
import com.pistream.viewer.signaling.SignalingJson
import com.pistream.viewer.webrtc.InboundVideoStats
import com.pistream.viewer.webrtc.PeerConnectionState
import com.pistream.viewer.webrtc.PeerEvent
import com.pistream.viewer.webrtc.PeerSession
import com.pistream.viewer.webrtc.RemoteVideoTrack
import com.pistream.viewer.webrtc.WebRtcEngine
import kotlinx.coroutines.ExperimentalCoroutinesApi
import kotlinx.coroutines.channels.Channel
import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.flow.consumeAsFlow
import kotlinx.coroutines.flow.receiveAsFlow
import kotlinx.coroutines.test.TestScope
import kotlinx.coroutines.test.advanceTimeBy
import kotlinx.coroutines.test.runCurrent
import kotlinx.coroutines.test.runTest
import kotlinx.coroutines.test.testTimeSource
import kotlin.test.Test
import kotlin.test.assertEquals
import kotlin.test.assertFalse
import kotlin.test.assertNotNull
import kotlin.test.assertNull
import kotlin.test.assertSame
import kotlin.test.assertTrue
import kotlin.time.Duration.Companion.seconds

@OptIn(ExperimentalCoroutinesApi::class)
class ViewerControllerTest {

    private val signaling = FakeSignalingConnector()
    private val webRtc = FakeWebRtcEngine()

    private fun TestScope.controller() = ViewerController(
        signaling = signaling,
        webRtc = webRtc,
        scope = backgroundScope,
        iceServers = listOf("stun:test"),
        timeSource = testTimeSource,
        consoleLog = {},
    )

    private fun offer(sdp: String = "offer-sdp") = SignalMessage(
        type = SignalMessage.OFFER,
        data = SignalingJson.encodeToJsonElement(SessionDescription.serializer(), SessionDescription("offer", sdp)),
        room = "default",
    )

    private fun candidate(value: String) = SignalMessage(
        type = SignalMessage.CANDIDATE,
        data = SignalingJson.encodeToJsonElement(IceCandidate.serializer(), IceCandidate(value, "0", 0)),
        room = "default",
    )

    @Test
    fun answersTheOfferAndExchangesCandidates() = runTest {
        val controller = controller()
        controller.connect("192.168.0.10:8080", "default")
        assertEquals(ConnectionStatus.ConnectingSignaling, controller.state.value.status)
        runCurrent()
        assertEquals("ws://192.168.0.10:8080/join?room=default", signaling.lastUrl)
        assertEquals(ConnectionStatus.WaitingForOffer, controller.state.value.status)

        val channel = signaling.channels.single()
        channel.incoming.send(offer())
        runCurrent()
        val peer = webRtc.sessions.single()
        assertEquals(listOf("stun:test"), webRtc.iceServers)
        assertEquals("offer-sdp", peer.acceptedOffer?.sdp)
        val answer = channel.sent.single()
        assertEquals(SignalMessage.ANSWER, answer.type)
        assertEquals("default", answer.room)
        assertEquals(
            SessionDescription("answer", "answer-to-offer-sdp"),
            SignalingJson.decodeFromJsonElement(SessionDescription.serializer(), answer.data!!),
        )
        assertEquals(ConnectionStatus.ConnectingMedia, controller.state.value.status)

        channel.incoming.send(candidate("remote-1"))
        runCurrent()
        assertEquals(listOf("remote-1"), peer.remoteCandidates.map { it.candidate })

        peer.eventChannel.send(PeerEvent.LocalCandidate(IceCandidate("local-1", "0", 0)))
        runCurrent()
        val sentCandidate = channel.sent.last()
        assertEquals(SignalMessage.CANDIDATE, sentCandidate.type)
        assertEquals("default", sentCandidate.room)
        assertEquals("local-1", SignalingJson.decodeFromJsonElement(IceCandidate.serializer(), sentCandidate.data!!).candidate)

        val track = object : RemoteVideoTrack {}
        peer.eventChannel.send(PeerEvent.RemoteVideo(track))
        peer.eventChannel.send(PeerEvent.StateChanged(PeerConnectionState.Connected))
        runCurrent()
        assertEquals(ConnectionStatus.Connected, controller.state.value.status)
        assertSame(track, controller.state.value.video)
        assertNull(controller.state.value.error)
    }

    @Test
    fun reportsVideoStatisticsWhileConnected() = runTest {
        val controller = controller()
        controller.connect("h:8080", "default")
        runCurrent()
        signaling.channels.single().incoming.send(offer())
        runCurrent()
        val peer = webRtc.sessions.single()
        peer.stats = InboundVideoStats(framesDecoded = 100, frameWidth = 638, frameHeight = 480, packetsLost = 0)
        peer.eventChannel.send(PeerEvent.StateChanged(PeerConnectionState.Connected))
        runCurrent()
        assertEquals(VideoStats(638, 480, null, 100, 0), controller.state.value.stats)

        peer.stats = InboundVideoStats(framesDecoded = 130, frameWidth = 638, frameHeight = 480, packetsLost = 2)
        advanceTimeBy(1.seconds)
        runCurrent()
        assertEquals(VideoStats(638, 480, 30.0, 130, 2), controller.state.value.stats)
    }

    @Test
    fun explainsWhenMediaDoesNotConnect() = runTest {
        val controller = controller()
        controller.connect("h:8080", "default")
        runCurrent()
        signaling.channels.single().incoming.send(offer())
        runCurrent()
        advanceTimeBy(14.seconds)
        runCurrent()
        assertNull(controller.state.value.error)
        advanceTimeBy(2.seconds)
        runCurrent()
        assertEquals(ConnectionStatus.ConnectingMedia, controller.state.value.status)
        assertTrue(controller.state.value.error!!.contains("make sure no other viewer is connected to room \"default\""))

        // Connecting later clears the hint.
        webRtc.sessions.single().eventChannel.send(PeerEvent.StateChanged(PeerConnectionState.Connected))
        runCurrent()
        assertNull(controller.state.value.error)
    }

    @Test
    fun ignoresCandidatesBeforeTheFirstOffer() = runTest {
        val controller = controller()
        controller.connect("h:8080", "default")
        runCurrent()
        signaling.channels.single().incoming.send(candidate("early"))
        runCurrent()
        assertTrue(webRtc.sessions.isEmpty())
        assertEquals(ConnectionStatus.WaitingForOffer, controller.state.value.status)
    }

    @Test
    fun everyOfferGetsANewPeerConnection() = runTest {
        val controller = controller()
        controller.connect("h:8080", "default")
        runCurrent()
        val channel = signaling.channels.single()
        channel.incoming.send(offer("first"))
        runCurrent()
        channel.incoming.send(offer("second"))
        runCurrent()
        val (first, second) = webRtc.sessions
        assertTrue(first.closed)
        assertFalse(second.closed)
        assertEquals("second", second.acceptedOffer?.sdp)

        // Late events from the replaced connection are ignored.
        first.eventChannel.trySend(PeerEvent.StateChanged(PeerConnectionState.Connected))
        runCurrent()
        assertEquals(ConnectionStatus.ConnectingMedia, controller.state.value.status)
    }

    @Test
    fun mediaFailureClosesThePeerAndWaitsForTheNextOffer() = runTest {
        val controller = controller()
        controller.connect("h:8080", "default")
        runCurrent()
        signaling.channels.single().incoming.send(offer())
        runCurrent()
        val peer = webRtc.sessions.single()
        peer.eventChannel.send(PeerEvent.StateChanged(PeerConnectionState.Failed))
        runCurrent()
        assertTrue(peer.closed)
        assertEquals(ConnectionStatus.WaitingForOffer, controller.state.value.status)
        assertNotNull(controller.state.value.error)
        assertFalse(signaling.channels.single().closed)
    }

    @Test
    fun signalingLossFailsAndReleasesEverything() = runTest {
        val controller = controller()
        controller.connect("h:8080", "default")
        runCurrent()
        val channel = signaling.channels.single()
        channel.incoming.send(offer())
        runCurrent()
        channel.incoming.close()
        runCurrent()
        assertEquals(ConnectionStatus.Failed, controller.state.value.status)
        assertEquals("The signaling server closed the connection", controller.state.value.error)
        assertTrue(webRtc.sessions.single().closed)
        assertTrue(channel.closed)
        assertNull(controller.state.value.video)
    }

    @Test
    fun connectFailureIsReportedWithTheUrlAndHint() = runTest {
        val controller = controller()
        signaling.failure = IllegalStateException("connection refused")
        controller.connect("h:8080", "default", failureHint = "Local network access was denied")
        runCurrent()
        assertEquals(ConnectionStatus.Failed, controller.state.value.status)
        assertEquals(
            "Cannot connect to the signaling server at ws://h:8080/join?room=default: connection refused. " +
                "Local network access was denied",
            controller.state.value.error,
        )
    }

    @Test
    fun negotiationFailureFailsTheSession() = runTest {
        val controller = controller()
        webRtc.acceptFailure = IllegalStateException("no H.264 decoder")
        controller.connect("h:8080", "default")
        runCurrent()
        val channel = signaling.channels.single()
        channel.incoming.send(offer())
        runCurrent()
        assertEquals(ConnectionStatus.Failed, controller.state.value.status)
        assertEquals("WebRTC negotiation failed: no H.264 decoder", controller.state.value.error)
        assertTrue(webRtc.sessions.single().closed)
        assertTrue(channel.closed)
    }

    @Test
    fun invalidInputFailsWithoutConnecting() = runTest {
        val controller = controller()
        controller.connect("", "default")
        runCurrent()
        assertEquals(ConnectionStatus.Failed, controller.state.value.status)
        assertEquals("Signaling server URL is empty", controller.state.value.error)
        assertTrue(signaling.channels.isEmpty())
    }

    @Test
    fun disconnectReleasesResourcesAndAllowsReconnecting() = runTest {
        val controller = controller()
        controller.connect("h:8080", "default")
        runCurrent()
        val first = signaling.channels.single()
        first.incoming.send(offer())
        runCurrent()

        controller.disconnect()
        runCurrent()
        assertEquals(ConnectionStatus.Disconnected, controller.state.value.status)
        assertTrue(webRtc.sessions.single().closed)
        assertTrue(first.closed)

        controller.connect("h:8080", "default")
        runCurrent()
        assertEquals(2, signaling.channels.size)
        assertEquals(ConnectionStatus.WaitingForOffer, controller.state.value.status)
    }
}

private class FakeSignalingConnector : SignalingConnector {
    val channels = mutableListOf<FakeSignalingChannel>()
    var lastUrl: String? = null
    var failure: Exception? = null

    override suspend fun connect(url: String): SignalingChannel {
        lastUrl = url
        failure?.let { throw it }
        return FakeSignalingChannel().also { channels += it }
    }

    override fun close() = Unit
}

private class FakeSignalingChannel : SignalingChannel {
    val incoming = Channel<SignalMessage>(Channel.UNLIMITED)
    val sent = mutableListOf<SignalMessage>()
    var closed = false

    override val messages: Flow<SignalMessage> = incoming.consumeAsFlow()

    override suspend fun send(message: SignalMessage) {
        sent += message
    }

    override suspend fun close() {
        closed = true
    }
}

private class FakeWebRtcEngine : WebRtcEngine {
    val sessions = mutableListOf<FakePeerSession>()
    var iceServers: List<String>? = null
    var acceptFailure: Exception? = null

    override fun createPeerSession(iceServers: List<String>): PeerSession {
        this.iceServers = iceServers
        return FakePeerSession(acceptFailure).also { sessions += it }
    }
}

private class FakePeerSession(private val acceptFailure: Exception?) : PeerSession {
    val eventChannel = Channel<PeerEvent>(Channel.UNLIMITED)
    val remoteCandidates = mutableListOf<IceCandidate>()
    var acceptedOffer: SessionDescription? = null
    var stats: InboundVideoStats? = null
    var closed = false

    override val events: Flow<PeerEvent> = eventChannel.receiveAsFlow()

    override suspend fun acceptOffer(offer: SessionDescription): SessionDescription {
        acceptFailure?.let { throw it }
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
