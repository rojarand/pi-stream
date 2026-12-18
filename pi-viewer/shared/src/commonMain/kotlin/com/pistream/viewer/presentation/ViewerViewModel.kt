package com.pistream.viewer.presentation

import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.lifecycle.ViewModel
import androidx.lifecycle.viewModelScope
import com.pistream.viewer.platform.ViewerDependencies
import com.pistream.viewer.signaling.KtorSignalingConnector
import kotlinx.coroutines.flow.StateFlow

class ViewerViewModel(private val dependencies: ViewerDependencies) : ViewModel() {

    private val controller = ViewerController(
        signaling = KtorSignalingConnector(onUnparseableMessage = { println("pi-viewer: unparseable signaling message: $it") }),
        webRtc = dependencies.webRtc,
        scope = viewModelScope,
    )

    val state: StateFlow<ViewerState> = controller.state

    var serverUrl by mutableStateOf(dependencies.settings.load(KEY_SERVER) ?: dependencies.defaultServerUrl)
        private set

    var room by mutableStateOf(dependencies.settings.load(KEY_ROOM) ?: DEFAULT_ROOM)
        private set

    fun onServerUrlChange(value: String) {
        serverUrl = value
    }

    fun onRoomChange(value: String) {
        room = value
    }

    /** [localNetworkGranted] is false when the user denied the OS local network permission. */
    fun connect(localNetworkGranted: Boolean = true) {
        dependencies.settings.save(KEY_SERVER, serverUrl.trim())
        dependencies.settings.save(KEY_ROOM, room.trim())
        val hint = if (localNetworkGranted) {
            null
        } else {
            "Local network access was denied. Allow it in the system settings of Pi Viewer to reach LAN addresses"
        }
        controller.connect(serverUrl, room, hint)
    }

    fun disconnect() {
        controller.disconnect()
    }

    override fun onCleared() {
        controller.release()
    }

    private companion object {
        const val KEY_SERVER = "signalingServer"
        const val KEY_ROOM = "room"
        const val DEFAULT_ROOM = "default"
    }
}
