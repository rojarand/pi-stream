package com.pistream.viewer.platform

import android.content.pm.PackageManager
import android.os.Build
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.runtime.Composable
import androidx.compose.runtime.remember
import androidx.compose.ui.platform.LocalContext
import androidx.core.content.ContextCompat

private const val ACCESS_LOCAL_NETWORK = "android.permission.ACCESS_LOCAL_NETWORK"

/** Android 17 (API 37) blocks LAN sockets for apps targeting it until this permission is granted. */
private const val LOCAL_NETWORK_PERMISSION_API = 37

@Composable
actual fun rememberLocalNetworkAccess(): LocalNetworkAccess {
    val context = LocalContext.current
    val pending = remember { arrayOfNulls<(Boolean) -> Unit>(1) }
    val launcher = rememberLauncherForActivityResult(ActivityResultContracts.RequestPermission()) { granted ->
        pending[0]?.invoke(granted)
        pending[0] = null
    }
    return remember(context, launcher) {
        LocalNetworkAccess { onResult ->
            if (Build.VERSION.SDK_INT < LOCAL_NETWORK_PERMISSION_API ||
                ContextCompat.checkSelfPermission(context, ACCESS_LOCAL_NETWORK) == PackageManager.PERMISSION_GRANTED
            ) {
                onResult(true)
            } else {
                pending[0] = onResult
                launcher.launch(ACCESS_LOCAL_NETWORK)
            }
        }
    }
}
