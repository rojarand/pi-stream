package com.pistream.viewer.presentation

import com.pistream.viewer.signaling.Auth
import com.pistream.viewer.signaling.ClientInfo
import com.pistream.viewer.signaling.CloseCode
import com.pistream.viewer.signaling.Envelope
import com.pistream.viewer.signaling.ErrorPayload
import com.pistream.viewer.signaling.Hello
import com.pistream.viewer.signaling.InventoryChanged
import com.pistream.viewer.signaling.MachinePresence
import com.pistream.viewer.signaling.MessageType
import com.pistream.viewer.signaling.Presence
import com.pistream.viewer.signaling.SignalingChannel
import com.pistream.viewer.signaling.SignalingConnector
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Job
import kotlinx.coroutines.NonCancellable
import kotlinx.coroutines.channels.Channel
import kotlinx.coroutines.coroutineScope
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.flow.MutableSharedFlow
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.SharedFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asSharedFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.receiveAsFlow
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import kotlinx.coroutines.withTimeoutOrNull
import kotlin.time.Duration
import kotlin.time.Duration.Companion.seconds

/** Signaling as seen by one stream: its own messages, and a way to send. */
interface StreamSignaling {
    /** Registers [streamId] and returns the messages addressed to it. */
    fun openStream(streamId: String): StreamChannel
}

interface StreamChannel {
    val messages: Flow<Envelope>

    /** Sends a message for this stream. Throws when signaling is not connected. */
    suspend fun send(message: Envelope)

    fun close()
}

enum class LiveStatus { Stopped, Connecting, Connected, Reconnecting }

data class LiveState(
    val status: LiveStatus = LiveStatus.Stopped,
    /** Online machines of the account. Only meaningful while [status] is Connected. */
    val onlineMachines: Set<String> = emptySet(),
    val error: String? = null,
)

/** Supplies access tokens: [current] refreshes when needed, [refresh] always refreshes. */
interface AccessTokens {
    suspend fun current(): String
    suspend fun refresh(): String

    /** Time until the current token should be replaced on the open connection. */
    fun refreshDelay(): Duration
}

/**
 * The viewer's single signaling connection while signed in (spec sections 6.4, 9.2 and 10):
 * authenticates with `hello`, keeps presence, refreshes the token with `auth`, routes stream
 * messages to their [StreamChannel]s and reconnects with backoff.
 */
class LiveConnection(
    private val connector: SignalingConnector,
    private val tokens: AccessTokens,
    private val scope: CoroutineScope,
    private val clientVersion: String = "dev",
    private val welcomeTimeout: Duration = 10.seconds,
    private val maxBackoff: Duration = 30.seconds,
    private val log: (String) -> Unit = {},
) : StreamSignaling {
    private val _state = MutableStateFlow(LiveState())
    val state: StateFlow<LiveState> = _state.asStateFlow()

    private val _inventoryChanged = MutableSharedFlow<String?>(extraBufferCapacity = 8)

    /** Emits a machine ID when a machine's cameras changed (or came online). */
    val inventoryChanged: SharedFlow<String?> = _inventoryChanged.asSharedFlow()

    private val streams = mutableMapOf<String, Channel<Envelope>>()
    private var channel: SignalingChannel? = null
    private var job: Job? = null

    fun start(url: String) {
        stop()
        _state.value = LiveState(status = LiveStatus.Connecting)
        job = scope.launch { runLoop(url) }
    }

    fun stop() {
        job?.cancel()
        job = null
        channel = null
        _state.value = LiveState()
    }

    override fun openStream(streamId: String): StreamChannel {
        val inbox = Channel<Envelope>(Channel.UNLIMITED)
        streams[streamId] = inbox
        return object : StreamChannel {
            override val messages: Flow<Envelope> = inbox.receiveAsFlow()

            override suspend fun send(message: Envelope) {
                val current = channel ?: throw IllegalStateException("Not connected to the signaling server")
                current.send(message.copy(stream = streamId))
            }

            override fun close() {
                if (streams[streamId] === inbox) streams.remove(streamId)
                inbox.close()
            }
        }
    }

    private suspend fun runLoop(url: String) {
        var backoff = 1.seconds
        var forceRefresh = false
        while (true) {
            val result = try {
                connectOnce(url, forceRefresh) { backoff = 1.seconds }
            } catch (e: CancellationException) {
                throw e
            } catch (e: Exception) {
                ConnectionEnd(null, "Cannot connect to the signaling server: ${e.message ?: e::class.simpleName}")
            }
            channel = null
            forceRefresh = result.closeCode == CloseCode.UNAUTHORIZED || result.closeCode == CloseCode.TOKEN_EXPIRED
            _state.value = LiveState(status = LiveStatus.Reconnecting, error = result.reason)
            log("${result.reason}; reconnecting in ${backoff.inWholeSeconds} s")
            delay(backoff)
            backoff = minOf(backoff * 2, maxBackoff)
        }
    }

    private class ConnectionEnd(val closeCode: Int?, val reason: String)

    private suspend fun connectOnce(url: String, forceRefresh: Boolean, onWelcome: () -> Unit): ConnectionEnd {
        val token = if (forceRefresh) tokens.refresh() else tokens.current()
        val ch = connector.connect(url)
        try {
            ch.send(Envelope.of(MessageType.HELLO, Hello.serializer(), Hello(token, ClientInfo("pi-viewer", clientVersion))))
            return coroutineScope {
                val inbox = Channel<Envelope>(Channel.UNLIMITED)
                val reader = launch {
                    try {
                        ch.messages.collect { inbox.send(it) }
                    } finally {
                        inbox.close()
                    }
                }
                val welcome = withTimeoutOrNull(welcomeTimeout) { inbox.receiveCatching().getOrNull() }
                if (welcome?.type != MessageType.WELCOME) {
                    reader.cancel()
                    val code = ch.closeCode()
                    return@coroutineScope ConnectionEnd(code, describeClose(code, "The signaling server did not accept the connection"))
                }
                channel = ch
                onWelcome()
                _state.update { LiveState(status = LiveStatus.Connected) }
                log("Connected to the signaling server")
                val refresher = launch { refreshLoop(ch) }
                for (message in inbox) handle(message)
                refresher.cancel()
                val code = ch.closeCode()
                ConnectionEnd(code, describeClose(code, "The signaling connection was lost"))
            }
        } finally {
            withContext(NonCancellable) { ch.close() }
        }
    }

    private suspend fun refreshLoop(ch: SignalingChannel) {
        while (true) {
            delay(tokens.refreshDelay())
            val token = tokens.current()
            ch.send(Envelope.of(MessageType.AUTH, Auth.serializer(), Auth(token)))
        }
    }

    private suspend fun handle(message: Envelope) {
        when (message.type) {
            MessageType.PRESENCE -> {
                val presence = message.decode(Presence.serializer()) ?: return
                _state.update { it.copy(onlineMachines = presence.machines.filter { m -> m.online }.map { m -> m.machineId }.toSet()) }
            }

            MessageType.PRESENCE_CHANGED -> {
                val change = message.decode(MachinePresence.serializer()) ?: return
                _state.update {
                    it.copy(onlineMachines = if (change.online) it.onlineMachines + change.machineId else it.onlineMachines - change.machineId)
                }
                if (change.online) _inventoryChanged.emit(change.machineId)
            }

            MessageType.INVENTORY_CHANGED -> _inventoryChanged.emit(message.decode(InventoryChanged.serializer())?.machineId)

            MessageType.ERROR -> {
                val error = message.decode(ErrorPayload.serializer())
                log("Signaling error: ${error?.code}: ${error?.message}")
            }

            else -> {
                val id = message.stream ?: return
                streams[id]?.send(message)
            }
        }
    }

    private fun describeClose(code: Int?, fallback: String): String = when (code) {
        CloseCode.UNAUTHORIZED -> "The signaling server rejected the sign-in"
        CloseCode.TOKEN_EXPIRED -> "The signaling session expired"
        CloseCode.INVALID_MESSAGE -> "The signaling server rejected a message"
        else -> fallback
    }
}
