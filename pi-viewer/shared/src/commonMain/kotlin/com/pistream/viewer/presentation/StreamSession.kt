package com.pistream.viewer.presentation

import com.pistream.viewer.api.AccountApiException
import com.pistream.viewer.api.StreamGrant
import com.pistream.viewer.signaling.Envelope
import com.pistream.viewer.signaling.IceCandidate
import com.pistream.viewer.signaling.MessageType
import com.pistream.viewer.signaling.SdpPayload
import com.pistream.viewer.signaling.SessionDescription
import com.pistream.viewer.signaling.StreamEnd
import com.pistream.viewer.signaling.StreamEndReason
import com.pistream.viewer.signaling.StreamStart
import com.pistream.viewer.webrtc.DEFAULT_ICE_SERVERS
import com.pistream.viewer.webrtc.IceServer
import com.pistream.viewer.webrtc.InboundVideoStats
import com.pistream.viewer.webrtc.PeerConnectionState
import com.pistream.viewer.webrtc.PeerEvent
import com.pistream.viewer.webrtc.PeerSession
import com.pistream.viewer.webrtc.WebRtcEngine
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Job
import kotlinx.coroutines.NonCancellable
import kotlinx.coroutines.coroutineScope
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.collect
import kotlinx.coroutines.flow.takeWhile
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.job
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import kotlin.time.Duration
import kotlin.time.Duration.Companion.seconds
import kotlin.time.DurationUnit
import kotlin.time.TimeMark
import kotlin.time.TimeSource
import kotlin.uuid.ExperimentalUuidApi
import kotlin.uuid.Uuid

/**
 * Viewer side of one camera stream (spec section 9.2): obtains a grant, sends `stream.start`,
 * answers the machine's offer with a new peer connection, exchanges candidates and ends with
 * `stream.end`. All state changes happen on [scope]'s dispatcher (the main thread in the app).
 */
class StreamSession(
    private val grants: suspend () -> StreamGrant,
    private val signaling: StreamSignaling,
    private val webRtc: WebRtcEngine,
    private val scope: CoroutineScope,
    private val statsInterval: Duration = 1.seconds,
    private val mediaTimeout: Duration = 15.seconds,
    private val timeSource: TimeSource = TimeSource.Monotonic,
    private val consoleLog: (String) -> Unit = ::println,
    private val newStreamId: () -> String = ::randomStreamId,
) {
    private val _state = MutableStateFlow(StreamState())
    val state: StateFlow<StreamState> = _state.asStateFlow()

    private var job: Job? = null
    private var stream: StreamChannel? = null
    private var peer: ActivePeer? = null
    private val started: TimeMark = timeSource.markNow()

    fun start() {
        if (job != null) return
        _state.value = StreamState(status = StreamStatus.RequestingAccess)
        job = scope.launch { run() }
    }

    /** Ends the stream (sends `stream.end`) and releases everything. */
    fun stop() {
        val current = job ?: return
        job = null
        val channel = stream
        stream = null
        current.cancel()
        closePeer()
        if (channel != null) {
            scope.launch {
                try {
                    channel.send(Envelope.of(MessageType.STREAM_END, StreamEnd.serializer(), StreamEnd(StreamEndReason.STOPPED)))
                } catch (_: Exception) {
                    // Signaling is down; the machine notices through WebRTC.
                } finally {
                    channel.close()
                }
            }
        }
        if (_state.value.status.isActive) {
            _state.update { it.copy(status = StreamStatus.Ended, video = null, stats = null) }
            log("Stopped")
        }
    }

    private fun log(message: String) {
        val elapsed = started.elapsedNow().toDouble(DurationUnit.SECONDS)
        val tenths = (elapsed * 10).toLong()
        val line = "+${tenths / 10}.${tenths % 10}s  $message"
        consoleLog("pi-viewer: $line")
        _state.update { it.copy(log = (it.log + line).takeLast(MAX_LOG_LINES)) }
    }

    private class Failure(message: String) : Exception(message)

    private class ActivePeer(val session: PeerSession, val scope: CoroutineScope) {
        var statsStarted = false

        fun close() {
            scope.coroutineContext.job.cancel()
            session.close()
        }
    }

    private suspend fun run() {
        var channel: StreamChannel? = null
        try {
            log("Requesting access to the camera")
            val grant = try {
                grants()
            } catch (e: CancellationException) {
                throw e
            } catch (e: AccountApiException) {
                throw Failure(e.message ?: "The account server refused access")
            } catch (e: Exception) {
                throw Failure(e.message ?: "Cannot get access to the camera")
            }
            val iceServers = grant.iceServers.ifEmpty { DEFAULT_ICE_SERVERS }
            val streamId = newStreamId()
            channel = signaling.openStream(streamId)
            stream = channel
            try {
                channel.send(Envelope.of(MessageType.STREAM_START, StreamStart.serializer(), StreamStart(grant.grant)))
            } catch (e: CancellationException) {
                throw e
            } catch (e: Exception) {
                throw Failure(e.message ?: "Not connected to the signaling server")
            }
            _state.update { it.copy(status = StreamStatus.WaitingForOffer) }
            log("Requested the stream, waiting for the camera's offer")
            coroutineScope {
                channel.messages.takeWhile { message -> handleMessage(message, channel, iceServers, this) }.collect()
                closePeer() // lets coroutineScope complete (the peer's coroutines are its children)
            }
        } catch (e: CancellationException) {
            throw e
        } catch (e: Failure) {
            fail(e.message ?: "Unknown error")
        } catch (e: Exception) {
            fail(e.message ?: "Unknown error")
        } finally {
            closePeer()
            channel?.let { withContext(NonCancellable) { it.close() } }
        }
    }

    private fun fail(reason: String) {
        _state.update { it.copy(status = StreamStatus.Failed, error = reason, video = null, stats = null) }
        log("Error: $reason")
    }

    private fun closePeer() {
        peer?.close()
        peer = null
    }

    /** Handles one message; returns false when the stream has ended. */
    private suspend fun handleMessage(
        message: Envelope,
        channel: StreamChannel,
        iceServers: List<IceServer>,
        streamScope: CoroutineScope,
    ): Boolean {
        when (message.type) {
            MessageType.OFFER -> handleOffer(message, channel, iceServers, streamScope)
            MessageType.CANDIDATE -> handleRemoteCandidate(message)
            MessageType.STREAM_END -> {
                val reason = message.decode(StreamEnd.serializer())?.reason ?: StreamEndReason.FAILED
                closePeer()
                if (reason == StreamEndReason.STOPPED) {
                    _state.update { it.copy(status = StreamStatus.Ended, video = null, stats = null) }
                    log("The camera ended the stream")
                } else {
                    fail(describeEnd(reason))
                }
                return false
            }

            else -> log("Ignoring unexpected message \"${message.type}\"")
        }
        return true
    }

    private suspend fun handleOffer(
        message: Envelope,
        channel: StreamChannel,
        iceServers: List<IceServer>,
        streamScope: CoroutineScope,
    ) {
        val sdp = message.decode(SdpPayload.serializer())?.sdp
        if (sdp.isNullOrBlank()) {
            log("Ignoring offer without a session description")
            return
        }
        closePeer()
        _state.update { it.copy(status = StreamStatus.Negotiating, video = null, stats = null) }
        log("Received offer, creating answer")

        val session = try {
            webRtc.createPeerSession(iceServers)
        } catch (e: CancellationException) {
            throw e
        } catch (e: Exception) {
            throw Failure("Cannot create a WebRTC peer connection: ${e.message}")
        }
        val active = ActivePeer(session, CoroutineScope(streamScope.coroutineContext + Job(streamScope.coroutineContext.job)))
        peer = active
        active.scope.launch {
            session.events.collect { event -> handlePeerEvent(event, active, channel) }
        }

        val answer = try {
            session.acceptOffer(SessionDescription("offer", sdp))
        } catch (e: CancellationException) {
            throw e
        } catch (e: Exception) {
            throw Failure("WebRTC negotiation failed: ${e.message}")
        }
        channel.send(Envelope.of(MessageType.ANSWER, SdpPayload.serializer(), SdpPayload(answer.sdp)))
        log("Sent answer")
        active.scope.launch {
            delay(mediaTimeout)
            if (peer === active && _state.value.status != StreamStatus.Connected) {
                _state.update {
                    it.copy(
                        error = "No media after ${mediaTimeout.inWholeSeconds} s. Check that this device can reach the " +
                            "camera's network (without a TURN server, both must be on the same network).",
                    )
                }
                log("Media not connected after ${mediaTimeout.inWholeSeconds} s, still waiting")
            }
        }
        if (peer === active) {
            _state.update {
                if (it.status == StreamStatus.Negotiating) it.copy(status = StreamStatus.ConnectingMedia) else it
            }
        }
    }

    private suspend fun handleRemoteCandidate(message: Envelope) {
        val active = peer
        if (active == null) {
            log("Ignoring ICE candidate received before the offer")
            return
        }
        val candidate = message.decode(IceCandidate.serializer()) ?: run {
            log("Ignoring malformed ICE candidate")
            return
        }
        try {
            active.session.addRemoteCandidate(candidate)
        } catch (e: CancellationException) {
            throw e
        } catch (e: Exception) {
            log("Ignoring remote ICE candidate: ${e.message}")
        }
    }

    private suspend fun handlePeerEvent(event: PeerEvent, active: ActivePeer, channel: StreamChannel) {
        if (peer !== active) return
        when (event) {
            is PeerEvent.LocalCandidate -> try {
                channel.send(Envelope.of(MessageType.CANDIDATE, IceCandidate.serializer(), event.candidate))
            } catch (e: CancellationException) {
                throw e
            } catch (_: Exception) {
                // Signaling dropped; the candidates already exchanged may still be enough.
            }

            is PeerEvent.RemoteVideo -> {
                _state.update { it.copy(video = event.track) }
                log("Receiving the remote video track")
            }

            is PeerEvent.StateChanged -> handlePeerState(event.state, active, channel)
        }
    }

    private suspend fun handlePeerState(state: PeerConnectionState, active: ActivePeer, channel: StreamChannel) {
        when (state) {
            PeerConnectionState.New, PeerConnectionState.Closed -> Unit
            PeerConnectionState.Connecting -> _state.update {
                if (it.status == StreamStatus.Connected) it else it.copy(status = StreamStatus.ConnectingMedia)
            }

            PeerConnectionState.Connected -> {
                val recovered = _state.value.status == StreamStatus.Interrupted
                _state.update { it.copy(status = StreamStatus.Connected, error = null) }
                log(if (recovered) "Media connection recovered" else "Media connected")
                if (!active.statsStarted) {
                    active.statsStarted = true
                    active.scope.launch { pollStats(active) }
                }
            }

            PeerConnectionState.Disconnected -> {
                _state.update { it.copy(status = StreamStatus.Interrupted) }
                log("Media connection interrupted, waiting for ICE to recover")
            }

            PeerConnectionState.Failed -> {
                closePeer()
                try {
                    channel.send(Envelope.of(MessageType.STREAM_END, StreamEnd.serializer(), StreamEnd(StreamEndReason.FAILED)))
                } catch (_: Exception) {
                    // The machine notices through WebRTC as well.
                }
                fail("The media connection failed (ICE). Check that this device can reach the camera's network.")
                job?.cancel()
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
                _state.update { it.copy(stats = videoStatsOf(current, previous, elapsed)) }
                previous = current
                previousMark = timeSource.markNow()
            }
            delay(statsInterval)
        }
    }

    private companion object {
        const val MAX_LOG_LINES = 100
    }
}

internal fun describeEnd(reason: String): String = when (reason) {
    StreamEndReason.UNAUTHORIZED -> "Access to the camera was denied. Sign in again if this repeats."
    StreamEndReason.CAMERA_UNAVAILABLE -> "The camera is not available."
    StreamEndReason.MACHINE_OFFLINE -> "The machine is offline."
    StreamEndReason.BUSY -> "The machine is busy: too many viewers are watching."
    StreamEndReason.STOPPED -> "The stream was stopped."
    else -> "The stream failed on the machine."
}

@OptIn(ExperimentalUuidApi::class)
private fun randomStreamId(): String = Uuid.random().toString()
