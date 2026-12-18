package com.pistream.viewer.ui

import androidx.compose.runtime.Composable
import androidx.compose.ui.Modifier
import com.pistream.viewer.webrtc.RemoteVideoTrack

/**
 * Renders the remote video with the platform's native renderer, scaled to fit (letterboxed):
 * `SurfaceViewRenderer` on Android, `RTCMTLVideoView` on iOS and an HTML `<video>` element in the
 * browser.
 */
@Composable
expect fun VideoSurface(track: RemoteVideoTrack, modifier: Modifier = Modifier)
