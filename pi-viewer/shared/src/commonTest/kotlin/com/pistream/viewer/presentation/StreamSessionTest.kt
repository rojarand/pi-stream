package com.pistream.viewer.presentation

import com.pistream.viewer.FakeTrack
import com.pistream.viewer.FakeWebRtcEngine
import com.pistream.viewer.api.AccountApiException
import com.pistream.viewer.api.StreamGrant
import com.pistream.viewer.signaling.Envelope
import com.pistream.viewer.signaling.IceCandidate
import com.pistream.viewer.signaling.MessageType
import com.pistream.viewer.signaling.SdpPayload
import com.pistream.viewer.signaling.StreamEnd
import com.pistream.viewer.signaling.StreamEndReason
import com.pistream.viewer.signaling.StreamStart
import com.pistream.viewer.webrtc.IceServer
import com.pistream.viewer.webrtc.InboundVideoStats
import com.pistream.viewer.webrtc.PeerConnectionState
import com.pistream.viewer.webrtc.PeerEvent
import kotlinx.coroutines.ExperimentalCoroutinesApi
import kotlinx.coroutines.channels.Channel
import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.flow.receiveAsFlow
import kotlinx.coroutines.test.TestScope
import kotlinx.coroutines.test.advanceTimeBy
import kotlinx.coroutines.test.runCurrent
import kotlinx.coroutines.test.runTest
import kotlinx.coroutines.test.testTimeSource
import kotlin.test.Test
import kotlin.test.assertEquals
import kotlin.test.assertNotNull
import kotlin.test.assertNull
import kotlin.test.assertSame
import kotlin.test.assertTrue
import kotlin.time.Duration.Companion.seconds

private class FakeStreamSignaling : StreamSignaling {
    val opened = mutableListOf<String>()
    val inbox = Channel<Envelope>(Channel.UNLIMITED)
    val sent = mutableListOf<Envelope>()
    var connected = true
    var closed = false

    override fun openStream(streamId: String): StreamChannel {
        opened += streamId
        return object : StreamChannel {
            override val messages: Flow<Envelope> = inbox.receiveAsFlow()
            override suspend fun send(message: Envelope) {
                if (!connected) throw IllegalStateException("Not connected to the signaling server")
                sent += message.copy(stream = streamId)
            }

            override fun close() {
                closed = true
            }
        }
    }

    fun sentTypes() = sent.map { it.type }
}

@OptIn(ExperimentalCoroutinesApi::class)
class StreamSessionTest {
    private val signaling = FakeStreamSignaling()
    private val webRtc = FakeWebRtcEngine()
    private var grant: () -> StreamGrant = { StreamGrant("grant-1", "2030-01-01T00:00:00Z", listOf(IceServer(listOf("turn:t"), "u", "c"))) }

    private fun TestScope.session() = StreamSession(
        grants = { grant() },
        signaling = signaling,
        webRtc = webRtc,
        scope = backgroundScope,
        timeSource = testTimeSource,
        consoleLog = {},
        newStreamId = { "stream-1" },
    )

    private fun offer(sdp: String = "offer-sdp") = Envelope.of(MessageType.OFFER, SdpPayload.serializer(), SdpPayload(sdp), "stream-1")

    private fun candidate(value: String) = Envelope.of(MessageType.CANDIDATE, IceCandidate.serializer(), IceCandidate(value, "0", 0), "stream-1")

    private fun end(reason: String) = Envelope.of(MessageType.STREAM_END, StreamEnd.serializer(), StreamEnd(reason), "stream-1")

    @Test
    fun startsWithTheGrantAndAnswersTheOffer() = runTest {
        val s = session()
        s.start()
        runCurrent()
        assertEquals(listOf("stream-1"), signaling.opened)
        val start = signaling.sent.single()
        assertEquals(MessageType.STREAM_START, start.type)
        assertEquals("grant-1", start.decode(StreamStart.serializer())?.grant)
        assertEquals(StreamStatus.WaitingForOffer, s.state.value.status)

        signaling.inbox.send(offer())
        runCurrent()
        val peer = webRtc.sessions.single()
        assertEquals(listOf(IceServer(listOf("turn:t"), "u", "c")), webRtc.iceServers)
        assertEquals("offer-sdp", peer.acceptedOffer?.sdp)
        assertEquals(listOf(MessageType.STREAM_START, MessageType.ANSWER), signaling.sentTypes())
        assertEquals("answer-to-offer-sdp", signaling.sent.last().decode(SdpPayload.serializer())?.sdp)
        assertEquals(StreamStatus.ConnectingMedia, s.state.value.status)

        signaling.inbox.send(candidate("remote-1"))
        peer.eventChannel.send(PeerEvent.LocalCandidate(IceCandidate("local-1", "0", 0)))
        peer.eventChannel.send(PeerEvent.RemoteVideo(FakeTrack))
        runCurrent()
        assertEquals(listOf("remote-1"), peer.remoteCandidates.map { it.candidate })
        assertEquals("local-1", signaling.sent.last().decode(IceCandidate.serializer())?.candidate)
        assertSame(FakeTrack, s.state.value.video)

        peer.stats = InboundVideoStats(framesDecoded = 30, frameWidth = 638, frameHeight = 480, packetsLost = 0)
        peer.eventChannel.send(PeerEvent.StateChanged(PeerConnectionState.Connected))
        runCurrent()
        assertEquals(StreamStatus.Connected, s.state.value.status)
        peer.stats = InboundVideoStats(framesDecoded = 60, frameWidth = 638, frameHeight = 480, packetsLost = 0)
        advanceTimeBy(1.seconds + 1.seconds / 10)
        assertEquals(30.0, s.state.value.stats?.framesPerSecond!!, 3.0)
        assertEquals(638, s.state.value.stats?.width)

        s.stop()
        runCurrent()
        assertTrue(peer.closed)
        assertEquals(MessageType.STREAM_END, signaling.sent.last().type)
        assertEquals(StreamEndReason.STOPPED, signaling.sent.last().decode(StreamEnd.serializer())?.reason)
        assertTrue(signaling.closed)
        assertEquals(StreamStatus.Ended, s.state.value.status)
        assertNull(s.state.value.video)
    }

    @Test
    fun theMachineEndingTheStreamShowsTheReason() = runTest {
        val s = session()
        s.start()
        runCurrent()
        signaling.inbox.send(end(StreamEndReason.BUSY))
        runCurrent()
        assertEquals(StreamStatus.Failed, s.state.value.status)
        assertEquals("The machine is busy: too many viewers are watching.", s.state.value.error)
        assertTrue(signaling.closed)
        assertTrue(webRtc.sessions.isEmpty())
    }

    @Test
    fun aRefusedGrantFailsWithTheServerMessage() = runTest {
        grant = { throw AccountApiException(409, "camera_unavailable", "the camera is not available") }
        val s = session()
        s.start()
        runCurrent()
        assertEquals(StreamStatus.Failed, s.state.value.status)
        assertEquals("the camera is not available", s.state.value.error)
        assertTrue(signaling.opened.isEmpty())
    }

    @Test
    fun signalingDownFailsTheStart() = runTest {
        signaling.connected = false
        val s = session()
        s.start()
        runCurrent()
        assertEquals(StreamStatus.Failed, s.state.value.status)
        assertEquals("Not connected to the signaling server", s.state.value.error)
    }

    @Test
    fun mediaTimeoutAndIceFailureAreReported() = runTest {
        val s = session()
        s.start()
        runCurrent()
        signaling.inbox.send(offer())
        runCurrent()
        val peer = webRtc.sessions.single()
        advanceTimeBy(15.seconds + 1.seconds / 10)
        assertNotNull(s.state.value.error)
        assertTrue(s.state.value.error!!.startsWith("No media after 15 s"))
        assertEquals(StreamStatus.ConnectingMedia, s.state.value.status)

        peer.eventChannel.send(PeerEvent.StateChanged(PeerConnectionState.Failed))
        runCurrent()
        assertEquals(StreamStatus.Failed, s.state.value.status)
        assertTrue(peer.closed)
        assertEquals(StreamEndReason.FAILED, signaling.sent.last().decode(StreamEnd.serializer())?.reason)
    }

    @Test
    fun aNewOfferReplacesThePeerConnection() = runTest {
        val s = session()
        s.start()
        runCurrent()
        signaling.inbox.send(offer("first"))
        runCurrent()
        signaling.inbox.send(offer("second"))
        runCurrent()
        assertEquals(2, webRtc.sessions.size)
        assertTrue(webRtc.sessions[0].closed)
        assertEquals("second", webRtc.sessions[1].acceptedOffer?.sdp)
    }
}
