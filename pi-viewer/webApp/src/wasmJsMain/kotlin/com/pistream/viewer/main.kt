package com.pistream.viewer

import androidx.compose.ui.ExperimentalComposeUiApi
import androidx.compose.ui.window.ComposeViewport
import com.pistream.viewer.platform.browserViewerDependencies
import com.pistream.viewer.ui.App

@OptIn(ExperimentalComposeUiApi::class)
fun main() {
    val dependencies = browserViewerDependencies()
    ComposeViewport {
        App(dependencies)
    }
}
