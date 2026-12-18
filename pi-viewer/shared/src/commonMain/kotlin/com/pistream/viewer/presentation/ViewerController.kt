package com.pistream.viewer.presentation

import com.pistream.viewer.signaling.IceCandidate
import com.pistream.viewer.signaling.SessionDescription
import com.pistream.viewer.signaling.SignalMessage
import com.pistream.viewer.signaling.SignalingChannel
import com.pistream.viewer.signaling.SignalingConnector
import com.pistream.viewer.signaling.SignalingJson
import com.pistream.viewer.signaling.buildJoinUrl
import com.pistream.viewer.webrtc.DEFAULT_STUN_SERVER
import com.pistream.viewer.webrtc.InboundVideoStats
import com.pistream.viewer.webrtc.PeerConnectionState
import com.pistream.viewer.webrtc.PeerEvent
import com.pistream.viewer.webrtc.PeerSession
import com.pistream.viewer.webrtc.WebRtcEngine
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.CoroutineStart
import kotlinx.coroutines.Job
import kotlinx.coroutines.NonCancellable
import kotlinx.coroutines.coroutineScope
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.job
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import kotlinx.serialization.KSerializer
import kotlinx.serialization.json.JsonElement
import kotlin.time.Duration
import kotlin.time.Duration.Companion.seconds
import kotlin.time.DurationUnit
import kotlin.time.TimeMark
import kotlin.time.TimeSource

/**
 * Viewer side of the pi-stream protocol: one signaling connection plus at most one peer connection.
 *
 * pi-streamer is always the offerer. It sends an offer when the viewer joins and again after a
 * session fails, so every offer gets a fresh [PeerSession]. Signaling messages are handled one at a
 * time, which keeps remote ICE candidates behind the offer that precedes them.
 *
 * All state changes happen on [scope]'s dispatcher (the main thread in the app).
 */
class ViewerController(
    private val signaling: SignalingConnector,
    private val webRtc: WebRtcEngine,
    private val scope: CoroutineScope,
    private val iceServers: List<String> = listOf(DEFAULT_STUN_SERVER),
    private val statsInterval: Duration = 1.seconds,
    private val mediaTimeout: Duration = 15.seconds,
    private val timeSource: TimeSource = TimeSource.Monotonic,
    private val consoleLog: (String) -> Unit = ::println,
) {
    private val _state = MutableStateFlow(ViewerState())
    val state: StateFlow<ViewerState> = _state.asStateFlow()

    private var sessionJob: Job? = null
    private var sessionStart: TimeMark = timeSource.markNow()

    /**
     * Starts a session. [failureHint] is appended to connection errors, for example when the user
     * denied local network access.
     */
    fun connect(server: String, room: String, failureHint: String? = null) {
        if (sessionJob?.isActive == true) return
        val url = try {
            buildJoinUrl(server, room)
        } catch (e: IllegalArgumentException) {
            _state.update { it.copy(status = ConnectionStatus.Failed, error = e.message) }
            return
        }
        sessionStart = timeSource.markNow()
        _state.value = ViewerState(status = ConnectionStatus.ConnectingSignaling)
        log("Connecting to $url")
        val session = Session(url, room.trim(), failureHint)
        val job = scope.launch(start = CoroutineStart.LAZY) { session.run() }
        session.job = job
        sessionJob = job
        job.start()
    }

    fun disconnect() {
        val job = sessionJob ?: return
        sessionJob = null
        val wasActive = job.isActive
        job.cancel()
        _state.update { it.copy(status = ConnectionStatus.Disconnected, video = null, stats = null) }
        if (wasActive) log("Disconnected")
    }

    /** Disconnects and releases the signaling client. The controller cannot be used afterwards. */
    fun release() {
        disconnect()
        signaling.close()
    }

    private fun log(message: String) {
        val elapsed = sessionStart.elapsedNow().toDouble(DurationUnit.SECONDS)
        val seconds = (elapsed * 10).toLong()
        val line = "+${seconds / 10}.${seconds % 10}s  $message"
        consoleLog("pi-viewer: $line")
        _state.update { it.copy(log = (it.log + line).takeLast(MAX_LOG_LINES)) }
    }

    private class SessionFailure(message: String) : Exception(message)

    private class ActivePeer(val session: PeerSession, val scope: CoroutineScope) {
        var statsStarted = false

        fun close() {
            scope.coroutineContext.job.cancel()
            session.close()
        }
    }

    private inner class Session(
        private val url: String,
        private val room: String,
        private val failureHint: String?,
    ) {
        lateinit var job: Job
        private var peer: ActivePeer? = null

        private val isCurrent: Boolean get() = sessionJob === job

        private fun update(block: (ViewerState) -> ViewerState) {
            if (isCurrent) _state.update(block)
        }

        private fun sessionLog(message: String) {
            if (isCurrent) log(message)
        }

        suspend fun run() {
            var channel: SignalingChannel? = null
            try {
                channel = try {
                    signaling.connect(url)
                } catch (e: CancellationException) {
                    throw e
                } catch (e: Exception) {
                    throw SessionFailure("Cannot connect to the signaling server at $url: ${e.describe()}")
                }
                update { it.copy(status = ConnectionStatus.WaitingForOffer) }
                sessionLog("Joined room \"$room\", waiting for an offer from pi-streamer")
                coroutineScope {
                    channel.messages.collect { message -> handleMessage(message, channel, this) }
                    closePeer()
                }
                fail("The signaling server closed the connection")
            } catch (e: CancellationException) {
                throw e
            } catch (e: SessionFailure) {
                fail(e.message ?: "Unknown error")
            } catch (e: Exception) {
                fail("Signaling connection lost: ${e.describe()}")
            } finally {
                closePeer()
                channel?.let { withContext(NonCancellable) { it.close() } }
            }
        }

        private fun fail(reason: String) {
            val message = if (failureHint != null) "$reason. $failureHint" else reason
            update { it.copy(status = ConnectionStatus.Failed, error = message, video = null, stats = null) }
            sessionLog("Error: $message")
        }

        private fun closePeer() {
            peer?.close()
            peer = null
        }

        private suspend fun handleMessage(message: SignalMessage, channel: SignalingChannel, sessionScope: CoroutineScope) {
            when (message.type) {
                SignalMessage.OFFER -> handleOffer(message, channel, sessionScope)
                SignalMessage.CANDIDATE -> handleRemoteCandidate(message)
                // The server does not say who joined: pi-streamer (re)connecting, or another viewer,
                // which pi-streamer then serves instead of this one.
                SignalMessage.JOIN -> sessionLog("A peer joined the room (pi-streamer or another viewer)")
                // Answers from other viewers are broadcast to the whole room.
                SignalMessage.ANSWER -> Unit
                else -> sessionLog("Ignoring unknown signaling message \"${message.type}\"")
            }
        }

        private suspend fun handleOffer(message: SignalMessage, channel: SignalingChannel, sessionScope: CoroutineScope) {
            val offer = message.data.decodeOrNull(SessionDescription.serializer())
            if (offer == null || offer.sdp.isBlank()) {
                sessionLog("Ignoring offer without a session description")
                return
            }
            closePeer()
            update { it.copy(status = ConnectionStatus.Negotiating, video = null, stats = null) }
            sessionLog("Received offer, creating answer")

            val session = try {
                webRtc.createPeerSession(iceServers)
            } catch (e: CancellationException) {
                throw e
            } catch (e: Exception) {
                throw SessionFailure("Cannot create a WebRTC peer connection: ${e.describe()}")
            }
            val active = ActivePeer(session, CoroutineScope(sessionScope.coroutineContext + Job(sessionScope.coroutineContext.job)))
            peer = active
            active.scope.launch {
                session.events.collect { event -> handlePeerEvent(event, active, channel) }
            }

            val answer = try {
                session.acceptOffer(offer)
            } catch (e: CancellationException) {
                throw e
            } catch (e: Exception) {
                throw SessionFailure("WebRTC negotiation failed: ${e.describe()}")
            }
            channel.send(SignalMessage(SignalMessage.ANSWER, answer.encode(SessionDescription.serializer()), room))
            sessionLog("Sent answer")
            active.scope.launch {
                delay(mediaTimeout)
                if (peer === active && _state.value.status != ConnectionStatus.Connected) {
                    val message = "No media after ${mediaTimeout.inWholeSeconds} s. pi-streamer serves one viewer " +
                        "at a time: make sure no other viewer is connected to room \"$room\", and that this " +
                        "device can reach the streaming device on the network."
                    update { it.copy(error = message) }
                    sessionLog("Media not connected after ${mediaTimeout.inWholeSeconds} s, still waiting")
                }
            }
            if (peer === active) {
                update {
                    if (it.status == ConnectionStatus.Negotiating) it.copy(status = ConnectionStatus.ConnectingMedia) else it
                }
            }
        }

        private suspend fun handleRemoteCandidate(message: SignalMessage) {
            val active = peer
            if (active == null) {
                sessionLog("Ignoring ICE candidate received before an offer")
                return
            }
            val candidate = message.data.decodeOrNull(IceCandidate.serializer()) ?: run {
                sessionLog("Ignoring malformed ICE candidate")
                return
            }
            try {
                active.session.addRemoteCandidate(candidate)
            } catch (e: CancellationException) {
                throw e
            } catch (e: Exception) {
                // Candidates of an older or another viewer's session can still be in flight.
                sessionLog("Ignoring remote ICE candidate: ${e.describe()}")
            }
        }

        private suspend fun handlePeerEvent(event: PeerEvent, active: ActivePeer, channel: SignalingChannel) {
            if (peer !== active) return
            when (event) {
                is PeerEvent.LocalCandidate ->
                    channel.send(SignalMessage(SignalMessage.CANDIDATE, event.candidate.encode(IceCandidate.serializer()), room))

                is PeerEvent.RemoteVideo -> {
                    update { it.copy(video = event.track) }
                    sessionLog("Receiving the remote video track")
                }

                is PeerEvent.StateChanged -> handlePeerState(event.state, active)
            }
        }

        private fun handlePeerState(state: PeerConnectionState, active: ActivePeer) {
            when (state) {
                PeerConnectionState.New, PeerConnectionState.Closed -> Unit
                PeerConnectionState.Connecting -> update {
                    if (it.status == ConnectionStatus.Connected) it else it.copy(status = ConnectionStatus.ConnectingMedia)
                }

                PeerConnectionState.Connected -> {
                    val recovered = _state.value.status == ConnectionStatus.Interrupted
                    update { it.copy(status = ConnectionStatus.Connected, error = null) }
                    sessionLog(if (recovered) "Media connection recovered" else "Media connected")
                    if (!active.statsStarted) {
                        active.statsStarted = true
                        active.scope.launch { pollStats(active) }
                    }
                }

                PeerConnectionState.Disconnected -> {
                    update { it.copy(status = ConnectionStatus.Interrupted) }
                    sessionLog("Media connection interrupted, waiting for ICE to recover")
                }

                PeerConnectionState.Failed -> {
                    closePeer()
                    update {
                        it.copy(
                            status = ConnectionStatus.WaitingForOffer,
                            video = null,
                            stats = null,
                            error = "Media connection failed (ICE). The streamer will send a new offer. " +
                                "If this repeats, check that both devices are on the same network.",
                        )
                    }
                    sessionLog("Media connection failed, waiting for a new offer from pi-streamer")
                }
            }
        }

        private suspend fun pollStats(active: ActivePeer) {
            var previous: InboundVideoStats? = null
            var previousMark: TimeMark? = null
            while (true) {
                val current = try {
                    active.session.inboundVideoStats()
                } catch (e: CancellationException) {
                    throw e
                } catch (_: Exception) {
                    null
                }
                if (current != null && peer === active) {
                    val elapsed = previousMark?.elapsedNow()?.toDouble(DurationUnit.SECONDS)
                    update { it.copy(stats = videoStatsOf(current, previous, elapsed)) }
                    previous = current
                    previousMark = timeSource.markNow()
                }
                delay(statsInterval)
            }
        }
    }

    private companion object {
        const val MAX_LOG_LINES = 100
    }
}

private fun <T> JsonElement?.decodeOrNull(serializer: KSerializer<T>): T? =
    this?.let {
        try {
            SignalingJson.decodeFromJsonElement(serializer, it)
        } catch (_: Exception) {
            null
        }
    }

private fun <T> T.encode(serializer: KSerializer<T>): JsonElement = SignalingJson.encodeToJsonElement(serializer, this)

private fun Throwable.describe(): String = message?.takeIf { it.isNotBlank() } ?: (this::class.simpleName ?: "unknown error")
