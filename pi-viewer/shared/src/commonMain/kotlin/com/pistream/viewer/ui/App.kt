package com.pistream.viewer.ui

import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.BoxWithConstraints
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ColumnScope
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.WindowInsets
import androidx.compose.foundation.layout.aspectRatio
import androidx.compose.foundation.layout.fillMaxHeight
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.safeDrawing
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.layout.windowInsetsPadding
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.KeyboardActions
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.Button
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.material3.darkColorScheme
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.platform.LocalFocusManager
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.ImeAction
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import androidx.lifecycle.viewmodel.compose.viewModel
import com.pistream.viewer.platform.ViewerDependencies
import com.pistream.viewer.platform.rememberLocalNetworkAccess
import com.pistream.viewer.presentation.ConnectionStatus
import com.pistream.viewer.presentation.VideoStats
import com.pistream.viewer.presentation.ViewerState
import com.pistream.viewer.presentation.ViewerViewModel
import kotlin.math.roundToInt

@Composable
fun App(dependencies: ViewerDependencies) {
    val viewModel = viewModel { ViewerViewModel(dependencies) }
    val state by viewModel.state.collectAsStateWithLifecycle()
    val localNetworkAccess = rememberLocalNetworkAccess()
    MaterialTheme(colorScheme = PiViewerColors) {
        ViewerScreen(
            state = state,
            serverUrl = viewModel.serverUrl,
            room = viewModel.room,
            onServerUrlChange = viewModel::onServerUrlChange,
            onRoomChange = viewModel::onRoomChange,
            onConnect = { localNetworkAccess.request { granted -> viewModel.connect(granted) } },
            onDisconnect = viewModel::disconnect,
        )
    }
}

private val PiViewerColors = darkColorScheme(
    primary = Color(0xFF4FC3F7),
    onPrimary = Color(0xFF00263A),
    background = Color(0xFF101418),
    surface = Color(0xFF101418),
    surfaceVariant = Color(0xFF1C2228),
    onSurfaceVariant = Color(0xFFB8C4CE),
    errorContainer = Color(0xFF5C1F1F),
    onErrorContainer = Color(0xFFFFDAD6),
)

@Composable
fun ViewerScreen(
    state: ViewerState,
    serverUrl: String,
    room: String,
    onServerUrlChange: (String) -> Unit,
    onRoomChange: (String) -> Unit,
    onConnect: () -> Unit,
    onDisconnect: () -> Unit,
) {
    val focusManager = LocalFocusManager.current
    val connect = {
        focusManager.clearFocus()
        onConnect()
    }
    Surface(modifier = Modifier.fillMaxSize(), color = MaterialTheme.colorScheme.background) {
        BoxWithConstraints(
            modifier = Modifier
                .fillMaxSize()
                .windowInsetsPadding(WindowInsets.safeDrawing)
                .padding(16.dp),
        ) {
            val wide = maxWidth >= 720.dp && maxWidth > maxHeight
            if (wide) {
                Row(horizontalArrangement = Arrangement.spacedBy(16.dp)) {
                    VideoPanel(
                        state = state,
                        modifier = Modifier.weight(1f).fillMaxHeight(),
                    )
                    Column(
                        modifier = Modifier.width(340.dp).fillMaxHeight().verticalScroll(rememberScrollState()),
                        verticalArrangement = Arrangement.spacedBy(12.dp),
                    ) {
                        Header(state.status)
                        StatsLine(state.stats)
                        Controls(state, serverUrl, room, onServerUrlChange, onRoomChange, connect, onDisconnect)
                        Diagnostics(state)
                    }
                }
            } else {
                Column(
                    modifier = Modifier.fillMaxSize().verticalScroll(rememberScrollState()),
                    verticalArrangement = Arrangement.spacedBy(12.dp),
                ) {
                    Header(state.status)
                    VideoPanel(
                        state = state,
                        modifier = Modifier.fillMaxWidth().aspectRatio(4f / 3f),
                    )
                    StatsLine(state.stats)
                    Controls(state, serverUrl, room, onServerUrlChange, onRoomChange, connect, onDisconnect)
                    Diagnostics(state)
                }
            }
        }
    }
}

@Composable
private fun Header(status: ConnectionStatus) {
    Row(
        modifier = Modifier.fillMaxWidth(),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Text(
            text = "Pi Viewer",
            style = MaterialTheme.typography.titleLarge,
            fontWeight = FontWeight.SemiBold,
            modifier = Modifier.weight(1f),
        )
        StatusChip(status)
    }
}

@Composable
private fun StatusChip(status: ConnectionStatus) {
    val color = when (status) {
        ConnectionStatus.Connected -> Color(0xFF66BB6A)
        ConnectionStatus.Failed -> Color(0xFFEF5350)
        ConnectionStatus.Disconnected -> Color(0xFF8A96A0)
        else -> Color(0xFFFFB74D)
    }
    Row(
        modifier = Modifier
            .clip(RoundedCornerShape(50))
            .background(MaterialTheme.colorScheme.surfaceVariant)
            .padding(horizontal = 10.dp, vertical = 4.dp),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(6.dp),
    ) {
        Box(Modifier.size(8.dp).clip(CircleShape).background(color))
        Text(
            text = status.label,
            style = MaterialTheme.typography.labelMedium,
            color = MaterialTheme.colorScheme.onSurfaceVariant,
            maxLines = 1,
            overflow = TextOverflow.Ellipsis,
        )
    }
}

/**
 * The remote camera stream. The native video view is only composed while a track exists, so no
 * Compose content is drawn on top of it (interop views do not support overlays on every platform).
 */
@Composable
private fun VideoPanel(state: ViewerState, modifier: Modifier) {
    Box(
        modifier = modifier
            .clip(RoundedCornerShape(12.dp))
            .background(Color.Black),
        contentAlignment = Alignment.Center,
    ) {
        val video = state.video
        if (video != null) {
            VideoSurface(track = video, modifier = Modifier.fillMaxSize())
        } else {
            Column(
                horizontalAlignment = Alignment.CenterHorizontally,
                verticalArrangement = Arrangement.spacedBy(12.dp),
                modifier = Modifier.padding(24.dp),
            ) {
                if (state.status.isActive) {
                    CircularProgressIndicator(modifier = Modifier.size(28.dp), strokeWidth = 3.dp)
                }
                Text(
                    text = when (state.status) {
                        ConnectionStatus.Disconnected -> "Not connected"
                        ConnectionStatus.Failed -> "Connection failed"
                        else -> state.status.label
                    },
                    color = Color(0xFFB8C4CE),
                    style = MaterialTheme.typography.bodyMedium,
                    textAlign = TextAlign.Center,
                )
            }
        }
    }
}

@Composable
private fun StatsLine(stats: VideoStats?) {
    val text = stats?.let {
        buildString {
            if (it.width > 0 && it.height > 0) append("${it.width} × ${it.height}") else append("Waiting for frames")
            it.framesPerSecond?.let { fps -> append("  ·  ${fps.roundToInt()} fps") }
            append("  ·  ${it.packetsLost} packets lost")
        }
    } ?: " "
    Text(
        text = text,
        style = MaterialTheme.typography.bodySmall,
        color = MaterialTheme.colorScheme.onSurfaceVariant,
        maxLines = 1,
    )
}

@Composable
private fun Controls(
    state: ViewerState,
    serverUrl: String,
    room: String,
    onServerUrlChange: (String) -> Unit,
    onRoomChange: (String) -> Unit,
    onConnect: () -> Unit,
    onDisconnect: () -> Unit,
) {
    val active = state.status.isActive
    Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
        OutlinedTextField(
            value = serverUrl,
            onValueChange = onServerUrlChange,
            label = { Text("Signaling server") },
            placeholder = { Text("ws://192.168.0.10:8080") },
            singleLine = true,
            enabled = !active,
            keyboardOptions = KeyboardOptions(
                keyboardType = KeyboardType.Uri,
                autoCorrectEnabled = false,
                imeAction = ImeAction.Next,
            ),
            modifier = Modifier.fillMaxWidth(),
        )
        OutlinedTextField(
            value = room,
            onValueChange = onRoomChange,
            label = { Text("Room") },
            singleLine = true,
            enabled = !active,
            keyboardOptions = KeyboardOptions(autoCorrectEnabled = false, imeAction = ImeAction.Go),
            keyboardActions = KeyboardActions(onGo = { if (!active) onConnect() }),
            modifier = Modifier.fillMaxWidth(),
        )
        Spacer(Modifier.size(4.dp))
        if (active) {
            OutlinedButton(onClick = onDisconnect, modifier = Modifier.fillMaxWidth().heightIn(min = 48.dp)) {
                Text("Disconnect")
            }
        } else {
            Button(
                onClick = onConnect,
                modifier = Modifier.fillMaxWidth().heightIn(min = 48.dp),
                colors = ButtonDefaults.buttonColors(),
            ) {
                Text("Connect")
            }
        }
    }
}

@Composable
private fun ColumnScope.Diagnostics(state: ViewerState) {
    state.error?.let { error ->
        Text(
            text = error,
            style = MaterialTheme.typography.bodyMedium,
            color = MaterialTheme.colorScheme.onErrorContainer,
            modifier = Modifier
                .fillMaxWidth()
                .clip(RoundedCornerShape(8.dp))
                .background(MaterialTheme.colorScheme.errorContainer)
                .padding(12.dp),
        )
    }
    if (state.log.isNotEmpty()) {
        Column(
            modifier = Modifier
                .fillMaxWidth()
                .clip(RoundedCornerShape(8.dp))
                .background(MaterialTheme.colorScheme.surfaceVariant)
                .padding(12.dp),
            verticalArrangement = Arrangement.spacedBy(2.dp),
        ) {
            Text(
                text = "Event log",
                style = MaterialTheme.typography.labelMedium,
                color = MaterialTheme.colorScheme.onSurfaceVariant,
            )
            state.log.takeLast(VISIBLE_LOG_LINES).forEach { line ->
                Text(
                    text = line,
                    fontFamily = FontFamily.Monospace,
                    fontSize = 11.sp,
                    lineHeight = 15.sp,
                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                )
            }
        }
    }
}

private const val VISIBLE_LOG_LINES = 12
