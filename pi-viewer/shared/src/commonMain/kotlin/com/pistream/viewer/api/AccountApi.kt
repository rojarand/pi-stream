package com.pistream.viewer.api

import com.pistream.viewer.signaling.SignalingJson
import com.pistream.viewer.webrtc.IceServer
import io.ktor.client.HttpClient
import io.ktor.client.request.header
import io.ktor.client.request.request
import io.ktor.client.request.setBody
import io.ktor.client.statement.bodyAsText
import io.ktor.http.ContentType
import io.ktor.http.HttpHeaders
import io.ktor.http.HttpMethod
import io.ktor.http.contentType
import io.ktor.http.isSuccess
import kotlinx.coroutines.CancellationException
import kotlinx.serialization.KSerializer
import kotlinx.serialization.Serializable

/** pi-account-server REST API v1 (docs/TECHNICAL_SPECIFICATION.md section 9.3). */
interface AccountApi {
    suspend fun register(email: String, password: String)
    suspend fun signIn(email: String, password: String): SessionResponse
    suspend fun refresh(refreshToken: String): SessionResponse
    suspend fun signOut(accessToken: String)
    suspend fun machines(accessToken: String): List<Machine>
    suspend fun renameMachine(accessToken: String, machineId: String, name: String)
    suspend fun removeMachine(accessToken: String, machineId: String)
    suspend fun renameCamera(accessToken: String, cameraId: String, name: String)
    suspend fun createPairingCode(accessToken: String): PairingCode
    suspend fun createStreamGrant(accessToken: String, machineId: String, cameraId: String): StreamGrant
}

/** An error response of the account server, or a transport failure (status 0). */
class AccountApiException(val status: Int, val code: String, message: String) : Exception(message) {
    val isUnauthorized: Boolean get() = status == 401
}

@Serializable
data class SessionResponse(
    val accountId: String,
    val email: String,
    val accessToken: String,
    val accessTokenExpiresAt: String,
    val refreshToken: String,
    val signalingUrl: String,
)

@Serializable
data class Camera(
    val id: String,
    val name: String,
    val deviceId: String = "",
    val status: String,
    val lastSeenAt: String? = null,
) {
    val isAvailable: Boolean get() = status == "available"
}

@Serializable
data class Machine(
    val id: String,
    val name: String,
    val createdAt: String = "",
    val lastSeenAt: String? = null,
    val cameras: List<Camera> = emptyList(),
)

@Serializable
data class PairingCode(val code: String, val expiresAt: String)

@Serializable
data class StreamGrant(val grant: String, val expiresAt: String, val iceServers: List<IceServer> = emptyList())

@Serializable
private data class Credentials(val email: String, val password: String)

@Serializable
private data class RefreshRequest(val refreshToken: String)

@Serializable
private data class MachinesResponse(val machines: List<Machine>)

@Serializable
private data class RenameRequest(val name: String)

@Serializable
private data class StreamGrantRequest(val machineId: String, val cameraId: String)

@Serializable
private data class ErrorResponse(val error: String = "", val message: String = "")

class KtorAccountApi(baseUrl: String) : AccountApi {
    private val base = baseUrl.trimEnd('/')
    private val client = HttpClient()

    override suspend fun register(email: String, password: String) {
        call<Credentials, Unit>(HttpMethod.Post, "/v1/accounts", null, Credentials.serializer(), Credentials(email, password), null)
    }

    override suspend fun signIn(email: String, password: String): SessionResponse =
        call(HttpMethod.Post, "/v1/sessions", null, Credentials.serializer(), Credentials(email, password), SessionResponse.serializer())!!

    override suspend fun refresh(refreshToken: String): SessionResponse =
        call(HttpMethod.Post, "/v1/sessions/refresh", null, RefreshRequest.serializer(), RefreshRequest(refreshToken), SessionResponse.serializer())!!

    override suspend fun signOut(accessToken: String) {
        call<Unit, Unit>(HttpMethod.Delete, "/v1/sessions/current", accessToken, null, null, null)
    }

    override suspend fun machines(accessToken: String): List<Machine> =
        call<Unit, MachinesResponse>(HttpMethod.Get, "/v1/machines", accessToken, null, null, MachinesResponse.serializer())!!.machines

    override suspend fun renameMachine(accessToken: String, machineId: String, name: String) {
        call<RenameRequest, Unit>(HttpMethod.Patch, "/v1/machines/$machineId", accessToken, RenameRequest.serializer(), RenameRequest(name), null)
    }

    override suspend fun removeMachine(accessToken: String, machineId: String) {
        call<Unit, Unit>(HttpMethod.Delete, "/v1/machines/$machineId", accessToken, null, null, null)
    }

    override suspend fun renameCamera(accessToken: String, cameraId: String, name: String) {
        call<RenameRequest, Unit>(HttpMethod.Patch, "/v1/cameras/$cameraId", accessToken, RenameRequest.serializer(), RenameRequest(name), null)
    }

    override suspend fun createPairingCode(accessToken: String): PairingCode =
        call<Unit, PairingCode>(HttpMethod.Post, "/v1/pairing-codes", accessToken, null, null, PairingCode.serializer())!!

    override suspend fun createStreamGrant(accessToken: String, machineId: String, cameraId: String): StreamGrant =
        call(
            HttpMethod.Post, "/v1/stream-grants", accessToken,
            StreamGrantRequest.serializer(), StreamGrantRequest(machineId, cameraId), StreamGrant.serializer(),
        )!!

    private suspend fun <B, R> call(
        method: HttpMethod,
        path: String,
        accessToken: String?,
        bodySerializer: KSerializer<B>?,
        body: B?,
        resultSerializer: KSerializer<R>?,
    ): R? {
        val response = try {
            client.request(base + path) {
                this.method = method
                accessToken?.let { header(HttpHeaders.Authorization, "Bearer $it") }
                if (bodySerializer != null && body != null) {
                    contentType(ContentType.Application.Json)
                    setBody(SignalingJson.encodeToString(bodySerializer, body))
                }
            }
        } catch (e: CancellationException) {
            throw e
        } catch (e: Exception) {
            throw AccountApiException(0, "network", "Cannot reach the account server at $base: ${e.message ?: e::class.simpleName}")
        }
        val text = response.bodyAsText()
        if (!response.status.isSuccess()) {
            val error = try {
                SignalingJson.decodeFromString(ErrorResponse.serializer(), text)
            } catch (_: Exception) {
                ErrorResponse()
            }
            throw AccountApiException(
                response.status.value,
                error.error,
                error.message.ifBlank { "Account server error ${response.status.value}" },
            )
        }
        return resultSerializer?.let { SignalingJson.decodeFromString(it, text) }
    }
}
