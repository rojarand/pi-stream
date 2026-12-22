package com.pistream.viewer.platform

import androidx.compose.runtime.Composable
import androidx.compose.runtime.remember
import com.pistream.viewer.webrtc.BrowserWebRtcEngine
import kotlinx.browser.localStorage

/** Builds the browser [ViewerDependencies]. */
fun browserViewerDependencies(): ViewerDependencies =
    ViewerDependencies(
        webRtc = BrowserWebRtcEngine(),
        settings = object : SettingsStore {
            override fun load(key: String): String? = localStorage.getItem("pi-viewer.$key")
            override fun save(key: String, value: String) = localStorage.setItem("pi-viewer.$key", value)
        },
    )

/** Browsers need no runtime permission for WebSocket or WebRTC connections. */
@Composable
actual fun rememberLocalNetworkAccess(): LocalNetworkAccess = remember { LocalNetworkAccess { it(true) } }
