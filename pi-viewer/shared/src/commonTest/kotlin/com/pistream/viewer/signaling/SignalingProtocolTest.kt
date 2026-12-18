package com.pistream.viewer.signaling

import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive
import kotlin.test.Test
import kotlin.test.assertEquals
import kotlin.test.assertFailsWith
import kotlin.test.assertNull

class SignalingProtocolTest {

    @Test
    fun buildsJoinUrlFromTheAcceptedServerForms() {
        val expected = "ws://192.168.0.10:8080/join?room=default"
        listOf(
            "192.168.0.10:8080",
            "ws://192.168.0.10:8080",
            "ws://192.168.0.10:8080/",
            "ws://192.168.0.10:8080/join",
            "http://192.168.0.10:8080",
            "  ws://192.168.0.10:8080  ",
        ).forEach { assertEquals(expected, buildJoinUrl(it, "default"), it) }
        assertEquals("wss://pi.example:443/join?room=default", buildJoinUrl("https://pi.example:443", "default"))
    }

    @Test
    fun encodesTheRoomName() {
        assertEquals("ws://h:8080/join?room=living%20room%2B1", buildJoinUrl("h:8080", " living room+1 "))
        assertEquals("ws://h:8080/join?room=k%C3%BCche", buildJoinUrl("h:8080", "küche"))
    }

    @Test
    fun rejectsInvalidInput() {
        assertFailsWith<IllegalArgumentException> { buildJoinUrl("", "default") }
        assertFailsWith<IllegalArgumentException> { buildJoinUrl("h:8080", " ") }
        assertFailsWith<IllegalArgumentException> { buildJoinUrl("ftp://h:8080", "default") }
        assertFailsWith<IllegalArgumentException> { buildJoinUrl("ws://h:8080/join?room=x", "default") }
    }

    @Test
    fun decodesMessagesSentByPiStreamerAndTheServer() {
        val offer = SignalingJson.decodeFromString(
            SignalMessage.serializer(),
            """{"type":"offer","data":{"type":"offer","sdp":"v=0\r\n"},"room":"default"}""",
        )
        assertEquals(SignalMessage.OFFER, offer.type)
        assertEquals(
            SessionDescription("offer", "v=0\r\n"),
            SignalingJson.decodeFromJsonElement(SessionDescription.serializer(), offer.data!!),
        )

        val candidate = SignalingJson.decodeFromString(
            SignalMessage.serializer(),
            """{"type":"candidate","data":{"candidate":"candidate:1 1 udp 1 192.168.0.213 5000 typ host","sdpMid":"0","sdpMLineIndex":0,"usernameFragment":null}}""",
        )
        val init = SignalingJson.decodeFromJsonElement(IceCandidate.serializer(), candidate.data!!)
        assertEquals("0", init.sdpMid)
        assertEquals(0, init.sdpMLineIndex)
        assertNull(init.usernameFragment)

        val join = SignalingJson.decodeFromString(
            SignalMessage.serializer(),
            """{"type":"join","data":{"status":"peer_joined"},"room":"default"}""",
        )
        assertEquals(SignalMessage.JOIN, join.type)
    }

    @Test
    fun encodesAnswersInTheEnvelopeTheServerRoutesByRoom() {
        val answer = SignalMessage(
            type = SignalMessage.ANSWER,
            data = SignalingJson.encodeToJsonElement(SessionDescription.serializer(), SessionDescription("answer", "sdp")),
            room = "default",
        )
        val json = SignalingJson.parseToJsonElement(SignalingJson.encodeToString(SignalMessage.serializer(), answer)).jsonObject
        assertEquals("answer", json["type"]!!.jsonPrimitive.content)
        assertEquals("default", json["room"]!!.jsonPrimitive.content)
        assertEquals("sdp", json["data"]!!.jsonObject["sdp"]!!.jsonPrimitive.content)
    }
}
