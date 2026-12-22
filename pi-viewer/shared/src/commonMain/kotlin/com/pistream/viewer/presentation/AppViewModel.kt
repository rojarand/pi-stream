package com.pistream.viewer.presentation

import androidx.lifecycle.ViewModel
import androidx.lifecycle.viewModelScope
import com.pistream.viewer.api.AccountApi
import com.pistream.viewer.api.AccountApiException
import com.pistream.viewer.api.KtorAccountApi
import com.pistream.viewer.api.Machine
import com.pistream.viewer.api.PairingCode
import com.pistream.viewer.auth.AuthManager
import com.pistream.viewer.auth.AuthState
import com.pistream.viewer.auth.SessionExpiredException
import com.pistream.viewer.platform.ViewerConfig
import com.pistream.viewer.platform.ViewerDependencies
import com.pistream.viewer.signaling.KtorSignalingConnector
import com.pistream.viewer.signaling.SignalingConnector
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.launch
import kotlin.time.Clock
import kotlin.time.Duration
import kotlin.time.Duration.Companion.seconds
import kotlin.time.ExperimentalTime

enum class MachinePresence { Online, Offline, Unknown }

data class WatchTarget(val machineId: String, val machineName: String, val cameraId: String, val cameraName: String)

data class HomeState(
    val machines: List<Machine> = emptyList(),
    val loading: Boolean = false,
    val error: String? = null,
    /** Shown while a pairing code is active. */
    val pairingCode: PairingCode? = null,
)

data class SignInState(
    val busy: Boolean = false,
    val error: String? = null,
)

/**
 * Screen-level state and actions of the viewer: account session, machines and cameras, pairing,
 * and the stream being watched. Protocol logic lives in [AuthManager], [LiveConnection] and
 * [StreamSession].
 */
@OptIn(ExperimentalTime::class)
class AppViewModel(
    private val dependencies: ViewerDependencies,
    private val api: AccountApi = KtorAccountApi(ViewerConfig.ACCOUNT_SERVER),
    connector: SignalingConnector = KtorSignalingConnector(onUnparseableMessage = { println("pi-viewer: unparseable signaling message: $it") }),
) : ViewModel() {

    val auth = AuthManager(api, dependencies.settings)

    val live = LiveConnection(
        connector = connector,
        tokens = object : AccessTokens {
            override suspend fun current(): String = auth.accessToken()
            override suspend fun refresh(): String = auth.refreshAccessToken()
            override fun refreshDelay(): Duration {
                val expires = auth.accessTokenExpiresAt ?: return 30.seconds
                return maxOf(expires - Clock.System.now() - 60.seconds, 10.seconds)
            }
        },
        scope = viewModelScope,
        log = { println("pi-viewer: $it") },
    )

    private val _signIn = MutableStateFlow(SignInState())
    val signIn: StateFlow<SignInState> = _signIn.asStateFlow()

    private val _home = MutableStateFlow(HomeState())
    val home: StateFlow<HomeState> = _home.asStateFlow()

    private val _watching = MutableStateFlow<Pair<WatchTarget, StreamSession>?>(null)
    val watching: StateFlow<Pair<WatchTarget, StreamSession>?> = _watching.asStateFlow()

    private var started = false
    private var lastSignedIn: AuthState.SignedIn? = null

    /**
     * Starts the session restore. Called once by the UI, after the platform's local network
     * permission was requested ([localNetworkGranted] is false if the user denied it).
     */
    fun start(localNetworkGranted: Boolean) {
        if (started) return
        started = true
        if (!localNetworkGranted) {
            _signIn.update { it.copy(error = LOCAL_NETWORK_DENIED) }
        }
        viewModelScope.launch {
            auth.state.collect { state ->
                when (state) {
                    is AuthState.SignedIn -> if (state != lastSignedIn) {
                        lastSignedIn = state
                        live.start(state.signalingUrl)
                        reloadMachines()
                    }

                    is AuthState.SignedOut, AuthState.Restoring -> if (lastSignedIn != null) {
                        lastSignedIn = null
                        stopWatching()
                        live.stop()
                        _home.value = HomeState()
                    }
                }
            }
        }
        viewModelScope.launch { live.inventoryChanged.collect { reloadMachines() } }
        viewModelScope.launch { auth.restore() }
    }

    fun signIn(email: String, password: String, createAccount: Boolean) {
        if (_signIn.value.busy) return
        _signIn.value = SignInState(busy = true)
        viewModelScope.launch {
            try {
                if (createAccount) auth.register(email, password) else auth.signIn(email, password)
                _signIn.value = SignInState()
            } catch (e: CancellationException) {
                throw e
            } catch (e: Exception) {
                _signIn.value = SignInState(error = e.message ?: "Sign-in failed")
            }
        }
    }

    fun signOut() {
        viewModelScope.launch { auth.signOut() }
    }

    fun reloadMachines() {
        viewModelScope.launch {
            _home.update { it.copy(loading = true) }
            try {
                val machines = api.machines(auth.accessToken())
                _home.update { it.copy(machines = machines, loading = false, error = null) }
            } catch (e: CancellationException) {
                throw e
            } catch (e: Exception) {
                _home.update { it.copy(loading = false, error = describe(e)) }
            }
        }
    }

    fun presenceOf(machineId: String, live: LiveState): MachinePresence = when {
        live.status != LiveStatus.Connected -> MachinePresence.Unknown
        machineId in live.onlineMachines -> MachinePresence.Online
        else -> MachinePresence.Offline
    }

    fun createPairingCode() = action { token ->
        val code = api.createPairingCode(token)
        _home.update { it.copy(pairingCode = code) }
    }

    fun dismissPairingCode() {
        _home.update { it.copy(pairingCode = null) }
        reloadMachines()
    }

    fun renameMachine(machineId: String, name: String) = action { token ->
        api.renameMachine(token, machineId, name)
        reloadMachines()
    }

    fun removeMachine(machineId: String) = action { token ->
        if (_watching.value?.first?.machineId == machineId) stopWatching()
        api.removeMachine(token, machineId)
        reloadMachines()
    }

    fun renameCamera(cameraId: String, name: String) = action { token ->
        api.renameCamera(token, cameraId, name)
        reloadMachines()
    }

    fun watch(target: WatchTarget, localNetworkGranted: Boolean = true) {
        stopWatching()
        val session = StreamSession(
            grants = { api.createStreamGrant(auth.accessToken(), target.machineId, target.cameraId) },
            signaling = live,
            webRtc = dependencies.webRtc,
            scope = viewModelScope,
        )
        _watching.value = target to session
        session.start()
        if (!localNetworkGranted) _home.update { it.copy(error = LOCAL_NETWORK_DENIED) }
    }

    fun stopWatching() {
        _watching.value?.second?.stop()
        _watching.value = null
    }

    private fun action(block: suspend (token: String) -> Unit) {
        viewModelScope.launch {
            try {
                block(auth.accessToken())
            } catch (e: CancellationException) {
                throw e
            } catch (e: Exception) {
                _home.update { it.copy(error = describe(e)) }
            }
        }
    }

    private fun describe(e: Exception): String = when (e) {
        is SessionExpiredException -> e.message ?: "Sign in again"
        is AccountApiException -> e.message ?: "Account server error"
        else -> e.message ?: "Unexpected error"
    }

    override fun onCleared() {
        stopWatching()
        live.stop()
    }

    private companion object {
        const val LOCAL_NETWORK_DENIED =
            "Local network access was denied. Allow it in the system settings of Pi Viewer to reach devices on your network."
    }
}
