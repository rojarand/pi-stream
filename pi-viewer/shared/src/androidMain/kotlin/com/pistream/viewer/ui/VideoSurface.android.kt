package com.pistream.viewer.ui

import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.aspectRatio
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.key
import androidx.compose.runtime.mutableFloatStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.viewinterop.AndroidView
import com.pistream.viewer.webrtc.AndroidRemoteVideoTrack
import com.pistream.viewer.webrtc.RemoteVideoTrack
import org.webrtc.RendererCommon
import org.webrtc.SurfaceViewRenderer

@Composable
actual fun VideoSurface(track: RemoteVideoTrack, modifier: Modifier) {
    val androidTrack = track as AndroidRemoteVideoTrack
    // A new renderer per track: the renderer's EGL state is bound to one stream.
    key(androidTrack) {
        // SurfaceViewRenderer stretches to whatever exact size Compose gives it, so fit it to the
        // decoded frame's aspect ratio here (letterboxing inside the black panel).
        var aspectRatio by remember { mutableFloatStateOf(DEFAULT_ASPECT_RATIO) }
        Box(modifier = modifier, contentAlignment = Alignment.Center) {
            AndroidView(
                factory = { context ->
                    SurfaceViewRenderer(context).apply {
                        init(
                            androidTrack.eglContext,
                            object : RendererCommon.RendererEvents {
                                override fun onFirstFrameRendered() = Unit

                                override fun onFrameResolutionChanged(width: Int, height: Int, rotation: Int) {
                                    val rotated = rotation % 180 != 0
                                    val w = if (rotated) height else width
                                    val h = if (rotated) width else height
                                    if (w > 0 && h > 0) post { aspectRatio = w.toFloat() / h }
                                }
                            },
                        )
                        setScalingType(RendererCommon.ScalingType.SCALE_ASPECT_FIT)
                        setEnableHardwareScaler(true)
                        androidTrack.addSink(this)
                    }
                },
                onRelease = { renderer ->
                    androidTrack.removeSink(renderer)
                    renderer.release()
                },
                modifier = Modifier.aspectRatio(aspectRatio),
            )
        }
    }
}

private const val DEFAULT_ASPECT_RATIO = 4f / 3f
