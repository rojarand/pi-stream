@file:OptIn(ExperimentalForeignApi::class)

package com.pistream.viewer.ui

import androidx.compose.runtime.Composable
import androidx.compose.runtime.key
import androidx.compose.ui.Modifier
import androidx.compose.ui.viewinterop.UIKitView
import com.pistream.viewer.webrtc.IosRemoteVideoTrack
import com.pistream.viewer.webrtc.RemoteVideoTrack
import kotlinx.cinterop.ExperimentalForeignApi
import platform.UIKit.UIColor
import platform.UIKit.UIViewContentMode
import swiftPMImport.pi.viewer.shared.RTCMTLVideoView

@Composable
actual fun VideoSurface(track: RemoteVideoTrack, modifier: Modifier) {
    val iosTrack = track as IosRemoteVideoTrack
    key(iosTrack) {
        UIKitView(
            factory = {
                RTCMTLVideoView().apply {
                    videoContentMode = UIViewContentMode.UIViewContentModeScaleAspectFit
                    backgroundColor = UIColor.blackColor
                    iosTrack.track.addRenderer(this)
                }
            },
            onRelease = { view -> iosTrack.track.removeRenderer(view) },
            modifier = modifier,
        )
    }
}
