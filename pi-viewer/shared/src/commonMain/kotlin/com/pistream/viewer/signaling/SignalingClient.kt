package com.pistream.viewer.signaling

import io.ktor.client.HttpClient
import io.ktor.client.plugins.websocket.DefaultClientWebSocketSession
import io.ktor.client.plugins.websocket.WebSockets
import io.ktor.client.plugins.websocket.webSocketSession
import io.ktor.websocket.Frame
import io.ktor.websocket.close
import io.ktor.websocket.readText
import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.flow.consumeAsFlow
import kotlinx.coroutines.flow.filterIsInstance
import kotlinx.coroutines.flow.mapNotNull
import kotlinx.coroutines.withTimeoutOrNull
import kotlin.time.Duration.Companion.seconds

/** Opens signaling connections. Separate from the channel so tests can fake it. */
interface SignalingConnector {
    /** Connects to the v1 WebSocket [url]. Throws if the WebSocket cannot be opened. */
    suspend fun connect(url: String): SignalingChannel

    fun close()
}

/** One open WebSocket connection to pi-signaling-server. */
interface SignalingChannel {
    /**
     * Incoming messages. Completes when the server closes the connection and throws on transport
     * errors. Collect it only once.
     */
    val messages: Flow<Envelope>

    suspend fun send(message: Envelope)

    /** The server's close code after [messages] completed, if it sent one. */
    suspend fun closeCode(): Int?

    suspend fun close()
}

class KtorSignalingConnector(
    private val onUnparseableMessage: (String) -> Unit = {},
) : SignalingConnector {
    private val client = HttpClient {
        install(WebSockets)
    }

    override suspend fun connect(url: String): SignalingChannel =
        KtorSignalingChannel(client.webSocketSession(url), onUnparseableMessage)

    override fun close() {
        client.close()
    }
}

private class KtorSignalingChannel(
    private val session: DefaultClientWebSocketSession,
    private val onUnparseableMessage: (String) -> Unit,
) : SignalingChannel {

    override val messages: Flow<Envelope> = session.incoming
        .consumeAsFlow()
        .filterIsInstance<Frame.Text>()
        .mapNotNull { frame ->
            val text = frame.readText()
            try {
                SignalingJson.decodeFromString(Envelope.serializer(), text)
            } catch (e: Exception) {
                onUnparseableMessage(text)
                null
            }
        }

    override suspend fun send(message: Envelope) {
        session.send(Frame.Text(SignalingJson.encodeToString(Envelope.serializer(), message)))
    }

    override suspend fun closeCode(): Int? =
        withTimeoutOrNull(1.seconds) { session.closeReason.await()?.code?.toInt() }

    override suspend fun close() {
        try {
            session.close()
        } catch (_: Exception) {
            // Already closed or the transport failed; nothing left to release.
        }
    }
}
