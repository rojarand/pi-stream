package com.pistream.viewer.platform

import com.pistream.viewer.webrtc.WebRtcEngine

/** Platform services, built by each app entry point (manual dependency construction). */
class ViewerDependencies(
    val webRtc: WebRtcEngine,
    val settings: SettingsStore,
    /** Initial signaling server shown on first launch, for example `ws://10.0.2.2:8080` on the emulator. */
    val defaultServerUrl: String,
)

/** Small key-value store for the last used server and room. */
interface SettingsStore {
    fun load(key: String): String?

    fun save(key: String, value: String)
}
