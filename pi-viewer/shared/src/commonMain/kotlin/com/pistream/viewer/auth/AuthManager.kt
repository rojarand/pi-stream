package com.pistream.viewer.auth

import com.pistream.viewer.api.AccountApi
import com.pistream.viewer.api.AccountApiException
import com.pistream.viewer.api.SessionResponse
import com.pistream.viewer.platform.SettingsStore
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock
import kotlin.time.Clock
import kotlin.time.Duration
import kotlin.time.Duration.Companion.seconds
import kotlin.time.ExperimentalTime
import kotlin.time.Instant

sealed interface AuthState {
    /** Checking a stored session on startup. */
    data object Restoring : AuthState

    data class SignedOut(val lastEmail: String = "", val message: String? = null) : AuthState

    data class SignedIn(val accountId: String, val email: String, val signalingUrl: String) : AuthState
}

/** Thrown when the session is gone (signed out, expired or revoked); the user must sign in again. */
class SessionExpiredException(message: String) : Exception(message)

/**
 * The viewer's account session: access token (15 min) and rotating refresh token (spec section
 * 6.3). The refresh token is stored in the platform settings store so the user stays signed in.
 */
@OptIn(ExperimentalTime::class)
class AuthManager(
    private val api: AccountApi,
    private val settings: SettingsStore,
    private val clock: Clock = Clock.System,
    private val refreshMargin: Duration = 60.seconds,
) {
    private val _state = MutableStateFlow<AuthState>(AuthState.Restoring)
    val state: StateFlow<AuthState> = _state.asStateFlow()

    private val mutex = Mutex()
    private var accessToken: String? = null
    private var accessExpiresAt: Instant? = null

    /** Expiry of the current access token, or null when signed out. */
    val accessTokenExpiresAt: Instant? get() = accessExpiresAt

    /** Restores a stored session at startup. */
    suspend fun restore() {
        val refresh = settings.load(KEY_REFRESH)
        if (refresh.isNullOrEmpty()) {
            _state.value = AuthState.SignedOut(settings.load(KEY_EMAIL).orEmpty())
            return
        }
        mutex.withLock {
            try {
                apply(api.refresh(refresh))
            } catch (e: CancellationException) {
                throw e
            } catch (e: AccountApiException) {
                if (e.isUnauthorized) {
                    clearLocked("Your session has ended. Sign in again.")
                } else {
                    // Offline or server down: stay signed out for now but keep the refresh token.
                    _state.value = AuthState.SignedOut(settings.load(KEY_EMAIL).orEmpty(), e.message)
                }
            }
        }
    }

    suspend fun signIn(email: String, password: String) {
        val session = api.signIn(email.trim(), password)
        mutex.withLock { apply(session) }
    }

    suspend fun register(email: String, password: String) {
        api.register(email.trim(), password)
        signIn(email, password)
    }

    suspend fun signOut() {
        val token = mutex.withLock { accessToken }
        if (token != null) {
            try {
                api.signOut(token)
            } catch (e: CancellationException) {
                throw e
            } catch (_: Exception) {
                // Signing out locally is enough; the session expires on the server.
            }
        }
        mutex.withLock { clearLocked(null) }
    }

    /** A valid access token, refreshed if it expires within the refresh margin. */
    suspend fun accessToken(): String = mutex.withLock {
        val token = accessToken
        val expires = accessExpiresAt
        if (token != null && expires != null && clock.now() + refreshMargin < expires) {
            token
        } else {
            refreshLocked()
        }
    }

    /** Forces a refresh, for example after the server rejected the current token. */
    suspend fun refreshAccessToken(): String = mutex.withLock { refreshLocked() }

    private suspend fun refreshLocked(): String {
        val refresh = settings.load(KEY_REFRESH)
        if (refresh.isNullOrEmpty()) throw SessionExpiredException("Not signed in")
        val session = try {
            api.refresh(refresh)
        } catch (e: AccountApiException) {
            if (e.isUnauthorized) {
                clearLocked("Your session has ended. Sign in again.")
                throw SessionExpiredException("Your session has ended. Sign in again.")
            }
            throw e
        }
        apply(session)
        return session.accessToken
    }

    private fun apply(session: SessionResponse) {
        accessToken = session.accessToken
        accessExpiresAt = try {
            Instant.parse(session.accessTokenExpiresAt)
        } catch (_: Exception) {
            clock.now() + 300.seconds
        }
        settings.save(KEY_REFRESH, session.refreshToken)
        settings.save(KEY_EMAIL, session.email)
        _state.value = AuthState.SignedIn(session.accountId, session.email, session.signalingUrl)
    }

    private fun clearLocked(message: String?) {
        accessToken = null
        accessExpiresAt = null
        settings.save(KEY_REFRESH, "")
        _state.value = AuthState.SignedOut(settings.load(KEY_EMAIL).orEmpty(), message)
    }

    private companion object {
        const val KEY_REFRESH = "auth.refreshToken"
        const val KEY_EMAIL = "auth.email"
    }
}
