package com.pistream.viewer.presentation

import com.pistream.viewer.FakeSignalingConnector
import com.pistream.viewer.signaling.Auth
import com.pistream.viewer.signaling.CloseCode
import com.pistream.viewer.signaling.Envelope
import com.pistream.viewer.signaling.Hello
import com.pistream.viewer.signaling.InventoryChanged
import com.pistream.viewer.signaling.MachinePresence
import com.pistream.viewer.signaling.MessageType
import com.pistream.viewer.signaling.Presence
import com.pistream.viewer.signaling.SdpPayload
import com.pistream.viewer.signaling.Welcome
import kotlinx.coroutines.ExperimentalCoroutinesApi
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.launch
import kotlinx.coroutines.test.TestScope
import kotlinx.coroutines.test.advanceTimeBy
import kotlinx.coroutines.test.runCurrent
import kotlinx.coroutines.test.runTest
import kotlin.test.Test
import kotlin.test.assertEquals
import kotlin.test.assertNull
import kotlin.time.Duration
import kotlin.time.Duration.Companion.minutes
import kotlin.time.Duration.Companion.seconds

@OptIn(ExperimentalCoroutinesApi::class)
class LiveConnectionTest {
    private val connector = FakeSignalingConnector()
    private var tokenNumber = 0
    private var refreshes = 0
    private val tokens = object : AccessTokens {
        override suspend fun current(): String = "token-${++tokenNumber}"
        override suspend fun refresh(): String {
            refreshes++
            return "refreshed-${++tokenNumber}"
        }

        override fun refreshDelay(): Duration = 14.minutes
    }

    private fun TestScope.live() = LiveConnection(connector, tokens, backgroundScope, clientVersion = "test")

    private fun welcome() = Envelope.of(MessageType.WELCOME, Welcome.serializer(), Welcome("viewer", "acc-1"))

    @Test
    fun saysHelloTracksPresenceAndRefreshesTheToken() = runTest {
        val live = live()
        live.start("ws://signal/v1/ws")
        runCurrent()
        assertEquals(listOf("ws://signal/v1/ws"), connector.urls)
        val channel = connector.channels.single()
        val hello = channel.sent.single()
        assertEquals(MessageType.HELLO, hello.type)
        assertEquals("token-1", hello.decode(Hello.serializer())?.token)
        assertEquals("pi-viewer", hello.decode(Hello.serializer())?.client?.app)
        assertEquals(LiveStatus.Connecting, live.state.value.status)

        channel.incoming.send(welcome())
        channel.incoming.send(Envelope.of(MessageType.PRESENCE, Presence.serializer(), Presence(listOf(MachinePresence("m1", true)))))
        runCurrent()
        assertEquals(LiveStatus.Connected, live.state.value.status)
        assertEquals(setOf("m1"), live.state.value.onlineMachines)

        val changed = mutableListOf<String?>()
        backgroundScope.launch { live.inventoryChanged.collect { changed += it } }
        channel.incoming.send(Envelope.of(MessageType.PRESENCE_CHANGED, MachinePresence.serializer(), MachinePresence("m2", true)))
        channel.incoming.send(Envelope.of(MessageType.PRESENCE_CHANGED, MachinePresence.serializer(), MachinePresence("m1", false)))
        channel.incoming.send(Envelope.of(MessageType.INVENTORY_CHANGED, InventoryChanged.serializer(), InventoryChanged("m2")))
        runCurrent()
        assertEquals(setOf("m2"), live.state.value.onlineMachines)
        assertEquals(listOf<String?>("m2", "m2"), changed) // came online, then inventory changed

        advanceTimeBy(14.minutes + 1.seconds)
        val auth = channel.sent.last()
        assertEquals(MessageType.AUTH, auth.type)
        assertEquals("token-2", auth.decode(Auth.serializer())?.token)
    }

    @Test
    fun routesStreamMessagesAndSendsWithTheStreamId() = runTest {
        val live = live()
        live.start("ws://signal/v1/ws")
        runCurrent()
        val channel = connector.channels.single()
        channel.incoming.send(welcome())
        runCurrent()

        val stream = live.openStream("s1")
        val other = live.openStream("s2")
        channel.incoming.send(Envelope.of(MessageType.OFFER, SdpPayload.serializer(), SdpPayload("v=0"), stream = "s1"))
        channel.incoming.send(Envelope.of(MessageType.OFFER, SdpPayload.serializer(), SdpPayload("unknown"), stream = "s9"))
        runCurrent()
        assertEquals("v=0", stream.messages.first().decode(SdpPayload.serializer())?.sdp)

        stream.send(Envelope.of(MessageType.ANSWER, SdpPayload.serializer(), SdpPayload("answer")))
        assertEquals("s1", channel.sent.last().stream)
        other.close()
        stream.close()
    }

    @Test
    fun reconnectsWithBackoffAndRefreshesTheTokenAfterAnAuthClose() = runTest {
        val live = live()
        live.start("ws://signal/v1/ws")
        runCurrent()
        val first = connector.channels.single()
        first.incoming.send(welcome())
        runCurrent()

        first.serverClose(CloseCode.TOKEN_EXPIRED)
        runCurrent()
        assertEquals(LiveStatus.Reconnecting, live.state.value.status)
        assertEquals("The signaling session expired", live.state.value.error)
        assertEquals(emptySet(), live.state.value.onlineMachines)

        advanceTimeBy(1.seconds + 1.seconds / 10)
        val second = connector.channels[1]
        assertEquals("refreshed-2", second.sent.single().decode(Hello.serializer())?.token)
        assertEquals(1, refreshes)
        second.incoming.send(welcome())
        runCurrent()
        assertEquals(LiveStatus.Connected, live.state.value.status)
        assertNull(live.state.value.error)

        // A failing connect backs off 1 s, then 2 s.
        connector.failNext = IllegalStateException("unreachable")
        second.serverClose()
        runCurrent()
        advanceTimeBy(1.seconds + 1.seconds / 10)
        assertEquals(3, connector.urls.size)
        assertEquals(2, connector.channels.size)
        advanceTimeBy(1.seconds)
        assertEquals(3, connector.urls.size)
        advanceTimeBy(1.seconds + 1.seconds / 10)
        assertEquals(4, connector.urls.size)

        live.stop()
        assertEquals(LiveStatus.Stopped, live.state.value.status)
    }
}
