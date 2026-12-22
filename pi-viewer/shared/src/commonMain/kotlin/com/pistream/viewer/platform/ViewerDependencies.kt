package com.pistream.viewer.platform

import com.pistream.viewer.webrtc.WebRtcEngine

/** Platform services, built by each app entry point (manual dependency construction). */
class ViewerDependencies(
    val webRtc: WebRtcEngine,
    val settings: SettingsStore,
)

/** Small key-value store; holds the refresh token and the last used email. */
interface SettingsStore {
    fun load(key: String): String?

    fun save(key: String, value: String)
}
