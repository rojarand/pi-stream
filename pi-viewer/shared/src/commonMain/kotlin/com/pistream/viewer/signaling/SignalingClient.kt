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

/** Opens signaling connections. Separate from the channel so tests can fake it. */
interface SignalingConnector {
    /** Connects to [url] (a full `/join?room=` URL). Throws if the WebSocket cannot be opened. */
    suspend fun connect(url: String): SignalingChannel

    fun close()
}

/** One open WebSocket connection to pi-signaling-server. */
interface SignalingChannel {
    /**
     * Incoming messages. Completes when the server closes the connection and throws on transport
     * errors. Collect it only once.
     */
    val messages: Flow<SignalMessage>

    suspend fun send(message: SignalMessage)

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

    override val messages: Flow<SignalMessage> = session.incoming
        .consumeAsFlow()
        .filterIsInstance<Frame.Text>()
        .mapNotNull { frame ->
            val text = frame.readText()
            try {
                SignalingJson.decodeFromString(SignalMessage.serializer(), text)
            } catch (e: Exception) {
                onUnparseableMessage(text)
                null
            }
        }

    override suspend fun send(message: SignalMessage) {
        session.send(Frame.Text(SignalingJson.encodeToString(SignalMessage.serializer(), message)))
    }

    override suspend fun close() {
        try {
            session.close()
        } catch (_: Exception) {
            // Already closed or the transport failed; nothing left to release.
        }
    }
}
