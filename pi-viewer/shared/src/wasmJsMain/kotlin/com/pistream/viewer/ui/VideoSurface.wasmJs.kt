@file:OptIn(ExperimentalWasmJsInterop::class)

package com.pistream.viewer.ui

import androidx.compose.runtime.Composable
import androidx.compose.runtime.key
import androidx.compose.ui.Modifier
import androidx.compose.ui.viewinterop.HtmlElementView
import com.pistream.viewer.webrtc.BrowserRemoteVideoTrack
import com.pistream.viewer.webrtc.MediaStream
import com.pistream.viewer.webrtc.RemoteVideoTrack
import kotlinx.browser.document
import org.w3c.dom.HTMLVideoElement
import kotlin.js.ExperimentalWasmJsInterop

@Composable
actual fun VideoSurface(track: RemoteVideoTrack, modifier: Modifier) {
    val stream = (track as BrowserRemoteVideoTrack).stream
    key(stream) {
        HtmlElementView(
            factory = {
                (document.createElement("video") as HTMLVideoElement).apply {
                    // Muted + playsInline satisfy autoplay policies (the stream has no audio anyway).
                    autoplay = true
                    muted = true
                    setAttribute("playsinline", "")
                    style.width = "100%"
                    style.height = "100%"
                    style.backgroundColor = "black"
                    // HTML elements are drawn above the Compose canvas, so Modifier.clip does not apply.
                    style.borderRadius = "${VIDEO_CORNER_RADIUS_DP}px"
                    style.setProperty("object-fit", "contain")
                    attachStream(this, stream)
                }
            },
            onRelease = { video -> detachStream(video) },
            modifier = modifier,
        )
    }
}

/** Must match the video panel's corner radius in App.kt (1 CSS px = 1 dp in the browser). */
private const val VIDEO_CORNER_RADIUS_DP = 12

private fun attachStream(video: HTMLVideoElement, stream: MediaStream): Unit =
    js("{ video.srcObject = stream; const p = video.play(); if (p) p.catch((e) => { if (e.name !== 'AbortError') console.warn('pi-viewer: video.play() failed', e); }); }")

private fun detachStream(video: HTMLVideoElement): Unit =
    js("{ video.pause(); video.srcObject = null; }")
