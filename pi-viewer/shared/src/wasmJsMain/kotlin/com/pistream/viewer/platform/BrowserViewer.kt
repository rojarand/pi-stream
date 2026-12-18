package com.pistream.viewer.platform

import androidx.compose.runtime.Composable
import androidx.compose.runtime.remember
import com.pistream.viewer.webrtc.BrowserWebRtcEngine
import kotlinx.browser.localStorage
import kotlinx.browser.window

/** Builds the browser [ViewerDependencies]. */
fun browserViewerDependencies(): ViewerDependencies {
    // By default the signaling server runs on the host that serves the page.
    val host = window.location.hostname.ifEmpty { "localhost" }
    return ViewerDependencies(
        webRtc = BrowserWebRtcEngine(),
        settings = object : SettingsStore {
            override fun load(key: String): String? = localStorage.getItem("pi-viewer.$key")
            override fun save(key: String, value: String) = localStorage.setItem("pi-viewer.$key", value)
        },
        defaultServerUrl = "ws://$host:8080",
    )
}

/** Browsers need no runtime permission for WebSocket or WebRTC connections. */
@Composable
actual fun rememberLocalNetworkAccess(): LocalNetworkAccess = remember { LocalNetworkAccess { it(true) } }
