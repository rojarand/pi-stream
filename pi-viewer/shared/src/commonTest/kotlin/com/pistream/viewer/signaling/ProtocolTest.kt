package com.pistream.viewer.signaling

import kotlinx.serialization.json.JsonObject
import kotlin.test.Test
import kotlin.test.assertEquals
import kotlin.test.assertNull

class ProtocolTest {

    @Test
    fun envelopeMatchesTheGoWireFormat() {
        val offer = SignalingJson.decodeFromString(
            Envelope.serializer(),
            """{"type":"offer","stream":"3f2b8c1e-6a0d-4c1e-9f61-2d0b5c7a9e10","payload":{"sdp":"v=0"},"extra":1}""",
        )
        assertEquals(MessageType.OFFER, offer.type)
        assertEquals("3f2b8c1e-6a0d-4c1e-9f61-2d0b5c7a9e10", offer.stream)
        assertEquals("v=0", offer.decode(SdpPayload.serializer())?.sdp)

        val start = Envelope.of(MessageType.STREAM_START, StreamStart.serializer(), StreamStart("g"), stream = "s1")
        assertEquals(
            """{"type":"stream.start","stream":"s1","payload":{"grant":"g"}}""",
            SignalingJson.encodeToString(Envelope.serializer(), start),
        )
    }

    @Test
    fun missingPayloadDefaultsToAnEmptyObject() {
        val welcome = SignalingJson.decodeFromString(Envelope.serializer(), """{"type":"welcome"}""")
        assertEquals(JsonObject(emptyMap()), welcome.payload)
        assertNull(welcome.decode(Welcome.serializer()))
        assertEquals(
            """{"type":"inventory.changed","payload":{}}""",
            SignalingJson.encodeToString(Envelope.serializer(), Envelope(MessageType.INVENTORY_CHANGED)),
        )
    }

    @Test
    fun candidatePayloadRoundTrips() {
        val candidate = IceCandidate("candidate:1 1 udp 1 192.168.0.2 5000 typ host", "0", 0)
        val env = Envelope.of(MessageType.CANDIDATE, IceCandidate.serializer(), candidate)
        val decoded = SignalingJson.decodeFromString(Envelope.serializer(), SignalingJson.encodeToString(Envelope.serializer(), env))
        assertEquals(candidate, decoded.decode(IceCandidate.serializer()))
    }
}
