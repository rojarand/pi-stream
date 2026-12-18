package com.pistream.viewer.platform

import android.content.Context
import com.pistream.viewer.webrtc.AndroidWebRtcEngine

/** Builds the Android [ViewerDependencies]. */
fun androidViewerDependencies(context: Context): ViewerDependencies {
    val appContext = context.applicationContext
    val preferences = appContext.getSharedPreferences("pi-viewer", Context.MODE_PRIVATE)
    return ViewerDependencies(
        webRtc = AndroidWebRtcEngine.get(appContext),
        settings = object : SettingsStore {
            override fun load(key: String): String? = preferences.getString(key, null)
            override fun save(key: String, value: String) = preferences.edit().putString(key, value).apply()
        },
        // The Android emulator reaches the host machine at 10.0.2.2.
        defaultServerUrl = "ws://10.0.2.2:8080",
    )
}
