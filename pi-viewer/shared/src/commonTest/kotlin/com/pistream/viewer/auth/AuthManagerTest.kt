package com.pistream.viewer.auth

import com.pistream.viewer.FakeAccountApi
import com.pistream.viewer.MapSettings
import com.pistream.viewer.api.AccountApiException
import kotlinx.coroutines.test.runTest
import kotlin.test.Test
import kotlin.test.assertEquals
import kotlin.test.assertFailsWith
import kotlin.test.assertIs
import kotlin.time.Clock
import kotlin.time.Duration.Companion.minutes
import kotlin.time.Duration.Companion.seconds
import kotlin.time.ExperimentalTime
import kotlin.time.Instant

@OptIn(ExperimentalTime::class)
class AuthManagerTest {
    private val api = FakeAccountApi()
    private val settings = MapSettings()
    private var now = Instant.parse("2030-01-01T00:00:00Z")
    private val clock = object : Clock {
        override fun now(): Instant = now
    }

    private fun manager() = AuthManager(api, settings, clock)

    @Test
    fun startsSignedOutWithoutAStoredSession() = runTest {
        settings.save("auth.email", "a@example.com")
        val auth = manager()
        auth.restore()
        assertEquals(AuthState.SignedOut("a@example.com"), auth.state.value)
        assertEquals(emptyList(), api.calls)
    }

    @Test
    fun signInStoresTheRefreshTokenAndRestoreUsesIt() = runTest {
        api.expiresAt = "2030-01-01T00:15:00Z"
        val auth = manager()
        auth.signIn(" a@example.com ", "secret password")
        assertEquals(AuthState.SignedIn("acc-1", "a@example.com", "ws://signal/v1/ws"), auth.state.value)
        assertEquals("refresh-1", settings.load("auth.refreshToken"))
        assertEquals("access-1", auth.accessToken())

        val restored = manager()
        restored.restore()
        assertIs<AuthState.SignedIn>(restored.state.value)
        assertEquals("refresh refresh-1", api.calls.last())
        assertEquals("refresh-2", settings.load("auth.refreshToken"))
    }

    @Test
    fun accessTokenIsRefreshedShortlyBeforeItExpires() = runTest {
        api.expiresAt = "2030-01-01T00:15:00Z"
        val auth = manager()
        auth.signIn("a@example.com", "secret password")
        now += 13.minutes
        assertEquals("access-1", auth.accessToken())
        api.expiresAt = "2030-01-01T00:30:00Z"
        now += 90.seconds
        assertEquals("access-2", auth.accessToken())
        assertEquals(1, api.refreshes)
    }

    @Test
    fun aRejectedRefreshSignsOut() = runTest {
        val auth = manager()
        auth.signIn("a@example.com", "secret password")
        api.refreshFails = AccountApiException(401, "unauthorized", "missing or invalid credentials")
        assertFailsWith<SessionExpiredException> { auth.refreshAccessToken() }
        assertEquals(AuthState.SignedOut("a@example.com", "Your session has ended. Sign in again."), auth.state.value)
        assertEquals("", settings.load("auth.refreshToken"))
    }

    @Test
    fun anUnreachableServerKeepsTheStoredSession() = runTest {
        settings.save("auth.refreshToken", "refresh-0")
        api.refreshFails = AccountApiException(0, "network", "Cannot reach the account server")
        val auth = manager()
        auth.restore()
        assertEquals(AuthState.SignedOut("", "Cannot reach the account server"), auth.state.value)
        assertEquals("refresh-0", settings.load("auth.refreshToken"))
    }

    @Test
    fun wrongPasswordStaysSignedOutAndSignOutClearsTheSession() = runTest {
        val auth = manager()
        auth.restore()
        assertFailsWith<AccountApiException> { auth.signIn("a@example.com", "wrong") }
        assertIs<AuthState.SignedOut>(auth.state.value)

        auth.signIn("a@example.com", "secret password")
        auth.signOut()
        assertEquals("signOut access-1", api.calls.last())
        assertEquals(AuthState.SignedOut("a@example.com"), auth.state.value)
        assertFailsWith<SessionExpiredException> { auth.accessToken() }
    }
}
