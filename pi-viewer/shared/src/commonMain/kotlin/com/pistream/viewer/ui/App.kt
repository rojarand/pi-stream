package com.pistream.viewer.ui

import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.WindowInsets
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.safeDrawing
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.windowInsetsPadding
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Surface
import androidx.compose.material3.darkColorScheme
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.unit.dp
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import androidx.lifecycle.viewmodel.compose.viewModel
import com.pistream.viewer.auth.AuthState
import com.pistream.viewer.platform.ViewerDependencies
import com.pistream.viewer.platform.rememberLocalNetworkAccess
import com.pistream.viewer.presentation.AppViewModel

@Composable
fun App(dependencies: ViewerDependencies) {
    val viewModel = viewModel { AppViewModel(dependencies) }
    val localNetworkAccess = rememberLocalNetworkAccess()
    // Android 17+ needs the local network permission before any LAN connection, including the
    // account server: ask once at startup, then restore the session.
    LaunchedEffect(Unit) { localNetworkAccess.request { granted -> viewModel.start(granted) } }

    val auth by viewModel.auth.state.collectAsStateWithLifecycle()
    val watching by viewModel.watching.collectAsStateWithLifecycle()
    MaterialTheme(colorScheme = PiViewerColors) {
        Surface(modifier = Modifier.fillMaxSize(), color = MaterialTheme.colorScheme.background) {
            Box(
                modifier = Modifier
                    .fillMaxSize()
                    .windowInsetsPadding(WindowInsets.safeDrawing)
                    .padding(16.dp),
            ) {
                when (val state = auth) {
                    AuthState.Restoring -> Box(Modifier.fillMaxSize(), contentAlignment = Alignment.Center) {
                        CircularProgressIndicator(modifier = Modifier.size(32.dp), strokeWidth = 3.dp)
                    }

                    is AuthState.SignedOut -> SignInScreen(viewModel, state)
                    is AuthState.SignedIn -> {
                        val current = watching
                        if (current != null) {
                            WatchScreen(target = current.first, session = current.second, onBack = viewModel::stopWatching)
                        } else {
                            MachinesScreen(viewModel, state, onWatch = { target ->
                                localNetworkAccess.request { granted -> viewModel.watch(target, granted) }
                            })
                        }
                    }
                }
            }
        }
    }
}

internal val PiViewerColors = darkColorScheme(
    primary = Color(0xFF4FC3F7),
    onPrimary = Color(0xFF00263A),
    background = Color(0xFF101418),
    surface = Color(0xFF101418),
    surfaceVariant = Color(0xFF1C2228),
    onSurfaceVariant = Color(0xFFB8C4CE),
    errorContainer = Color(0xFF5C1F1F),
    onErrorContainer = Color(0xFFFFDAD6),
)
