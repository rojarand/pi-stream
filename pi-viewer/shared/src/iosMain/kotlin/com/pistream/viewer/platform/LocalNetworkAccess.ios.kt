package com.pistream.viewer.platform

import androidx.compose.runtime.Composable
import androidx.compose.runtime.remember

/** iOS shows its own local network prompt on first LAN access (NSLocalNetworkUsageDescription). */
@Composable
actual fun rememberLocalNetworkAccess(): LocalNetworkAccess = remember { LocalNetworkAccess { it(true) } }
