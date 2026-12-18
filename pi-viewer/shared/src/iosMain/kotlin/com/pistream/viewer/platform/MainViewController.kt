package com.pistream.viewer.platform

import androidx.compose.ui.window.ComposeUIViewController
import com.pistream.viewer.ui.App
import com.pistream.viewer.webrtc.IosWebRtcEngine
import platform.Foundation.NSUserDefaults
import platform.UIKit.UIViewController

private val dependencies: ViewerDependencies by lazy {
    val defaults = NSUserDefaults.standardUserDefaults
    ViewerDependencies(
        webRtc = IosWebRtcEngine(),
        settings = object : SettingsStore {
            override fun load(key: String): String? = defaults.stringForKey(key)
            override fun save(key: String, value: String) = defaults.setObject(value, forKey = key)
        },
        // The iOS Simulator shares the Mac's network, so a signaling server on the Mac is localhost.
        defaultServerUrl = "ws://localhost:8080",
    )
}

/** Entry point used by the Swift app (`MainViewControllerKt.MainViewController()`). */
@Suppress("FunctionName", "unused")
fun MainViewController(): UIViewController = ComposeUIViewController { App(dependencies) }
