package com.pistream.viewer.signaling

import kotlinx.serialization.KSerializer
import kotlinx.serialization.Serializable
import kotlinx.serialization.json.Json
import kotlinx.serialization.json.JsonElement
import kotlinx.serialization.json.JsonObject

/**
 * pi-stream signaling protocol v1 (docs/TECHNICAL_SPECIFICATION.md section 9.2).
 *
 * Every message is an [Envelope]. The viewer authenticates with `hello` (access token), receives
 * `welcome` and a `presence` snapshot, starts streams with `stream.start` (grant from the account
 * server), answers the machine's `offer` and exchanges `candidate`s. `stream.end` ends a stream.
 */
@Serializable
data class Envelope(
    val type: String,
    val stream: String? = null,
    val id: String? = null,
    val payload: JsonElement = JsonObject(emptyMap()),
) {
    fun <T> decode(serializer: KSerializer<T>): T? =
        try {
            SignalingJson.decodeFromJsonElement(serializer, payload)
        } catch (_: Exception) {
            null
        }

    companion object {
        fun <T> of(type: String, serializer: KSerializer<T>, payload: T, stream: String? = null): Envelope =
            Envelope(type, stream, payload = SignalingJson.encodeToJsonElement(serializer, payload))
    }
}

object MessageType {
    const val HELLO = "hello"
    const val WELCOME = "welcome"
    const val AUTH = "auth"
    const val PRESENCE = "presence"
    const val PRESENCE_CHANGED = "presence.changed"
    const val INVENTORY_CHANGED = "inventory.changed"
    const val STREAM_START = "stream.start"
    const val OFFER = "offer"
    const val ANSWER = "answer"
    const val CANDIDATE = "candidate"
    const val STREAM_END = "stream.end"
    const val ERROR = "error"
}

object StreamEndReason {
    const val STOPPED = "stopped"
    const val UNAUTHORIZED = "unauthorized"
    const val CAMERA_UNAVAILABLE = "camera_unavailable"
    const val MACHINE_OFFLINE = "machine_offline"
    const val BUSY = "busy"
    const val FAILED = "failed"
}

object CloseCode {
    const val INVALID_MESSAGE = 4400
    const val UNAUTHORIZED = 4401
    const val REVOKED = 4403
    const val TOKEN_EXPIRED = 4408
}

@Serializable
data class ClientInfo(val app: String, val version: String)

@Serializable
data class Hello(val token: String, val client: ClientInfo)

@Serializable
data class Welcome(val role: String, val id: String)

@Serializable
data class Auth(val token: String)

@Serializable
data class MachinePresence(val machineId: String, val online: Boolean)

@Serializable
data class Presence(val machines: List<MachinePresence> = emptyList())

@Serializable
data class InventoryChanged(val machineId: String? = null)

@Serializable
data class StreamStart(val grant: String)

@Serializable
data class SdpPayload(val sdp: String)

@Serializable
data class StreamEnd(val reason: String)

@Serializable
data class ErrorPayload(val code: String, val message: String, val ref: String? = null)

/** `RTCSessionDescriptionInit`: `type` is "offer" or "answer". */
@Serializable
data class SessionDescription(
    val type: String,
    val sdp: String,
)

/** `RTCIceCandidateInit`, as produced by browsers, libwebrtc and pion. Also the `candidate` payload. */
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
