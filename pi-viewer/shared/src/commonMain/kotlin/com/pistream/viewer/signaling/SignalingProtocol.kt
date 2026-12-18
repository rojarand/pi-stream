package com.pistream.viewer.signaling

import kotlinx.serialization.Serializable
import kotlinx.serialization.json.Json
import kotlinx.serialization.json.JsonElement

/**
 * Envelope relayed by pi-signaling-server: `{"type", "data", "room"}`.
 *
 * Flow (pi-streamer is always the offerer, the viewer always answers):
 * - viewer opens `ws://<host>:8080/join?room=<room>`; the server sends `join` to the other members,
 * - pi-streamer sends `offer` (data = [SessionDescription]),
 * - viewer replies `answer` (data = [SessionDescription]),
 * - both sides trickle `candidate` (data = [IceCandidate]).
 *
 * `room` must be set on every outgoing message. Without it the server broadcasts to all clients.
 */
@Serializable
data class SignalMessage(
    val type: String,
    val data: JsonElement? = null,
    val room: String? = null,
) {
    companion object {
        const val OFFER = "offer"
        const val ANSWER = "answer"
        const val CANDIDATE = "candidate"
        const val JOIN = "join"
    }
}

/** `RTCSessionDescriptionInit`: `type` is "offer" or "answer". */
@Serializable
data class SessionDescription(
    val type: String,
    val sdp: String,
)

/** `RTCIceCandidateInit`, as produced by browsers and pion. */
@Serializable
data class IceCandidate(
    val candidate: String,
    val sdpMid: String? = null,
    val sdpMLineIndex: Int? = null,
    val usernameFragment: String? = null,
)

val SignalingJson: Json = Json {
    ignoreUnknownKeys = true
    explicitNulls = false
    encodeDefaults = true
}

/**
 * Builds the pi-signaling-server join URL from a user-entered server address and room.
 *
 * Accepted server forms: `host:port`, `ws://host:port`, `wss://host:port`, `http(s)://host:port`,
 * optionally ending with `/` or `/join`.
 */
fun buildJoinUrl(server: String, room: String): String {
    val trimmedRoom = room.trim()
    require(trimmedRoom.isNotEmpty()) { "Room name is empty" }
    var base = server.trim()
    require(base.isNotEmpty()) { "Signaling server URL is empty" }
    base = when {
        base.startsWith("ws://") || base.startsWith("wss://") -> base
        base.startsWith("http://") -> "ws://" + base.removePrefix("http://")
        base.startsWith("https://") -> "wss://" + base.removePrefix("https://")
        "://" in base -> throw IllegalArgumentException("Unsupported URL scheme in \"$server\". Use ws:// or wss://")
        else -> "ws://$base"
    }
    require('?' !in base && '#' !in base) { "Enter the server without a query, for example ws://192.168.0.10:8080" }
    base = base.trimEnd('/').removeSuffix("/join")
    val hostPart = base.substringAfter("://").substringBefore('/')
    require(hostPart.isNotEmpty() && ' ' !in hostPart) { "Invalid signaling server address \"$server\"" }
    return "$base/join?room=${encodeQueryValue(trimmedRoom)}"
}

private fun encodeQueryValue(value: String): String = buildString {
    for (byte in value.encodeToByteArray()) {
        val c = byte.toInt() and 0xFF
        val ch = c.toChar()
        if (ch.isLetterOrDigit() && c < 0x80 || ch in "-._~") {
            append(ch)
        } else {
            append('%')
            append("0123456789ABCDEF"[c shr 4])
            append("0123456789ABCDEF"[c and 0x0F])
        }
    }
}
