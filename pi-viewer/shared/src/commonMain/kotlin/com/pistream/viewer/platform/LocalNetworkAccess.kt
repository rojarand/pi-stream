package com.pistream.viewer.platform

import androidx.compose.runtime.Composable

/**
 * Requests the OS permission for local network (LAN) connections where it is a runtime permission:
 * `ACCESS_LOCAL_NETWORK` on Android 17+. Elsewhere access is granted immediately (iOS shows its own
 * local network prompt on first use, browsers need nothing).
 */
fun interface LocalNetworkAccess {
    fun request(onResult: (granted: Boolean) -> Unit)
}

@Composable
expect fun rememberLocalNetworkAccess(): LocalNetworkAccess
