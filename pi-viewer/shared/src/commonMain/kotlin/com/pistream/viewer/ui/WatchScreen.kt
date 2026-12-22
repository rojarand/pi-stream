package com.pistream.viewer.ui

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.BoxWithConstraints
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.aspectRatio
import androidx.compose.foundation.layout.fillMaxHeight
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import com.pistream.viewer.presentation.StreamSession
import com.pistream.viewer.presentation.StreamState
import com.pistream.viewer.presentation.StreamStatus
import com.pistream.viewer.presentation.WatchTarget

@Composable
internal fun WatchScreen(target: WatchTarget, session: StreamSession, onBack: () -> Unit) {
    val state by session.state.collectAsStateWithLifecycle()
    BoxWithConstraints(Modifier.fillMaxSize()) {
        val wide = maxWidth >= 720.dp && maxWidth > maxHeight
        if (wide) {
            Row(horizontalArrangement = Arrangement.spacedBy(16.dp)) {
                VideoPanel(state, Modifier.weight(1f).fillMaxHeight())
                Column(
                    modifier = Modifier.width(340.dp).fillMaxHeight().verticalScroll(rememberScrollState()),
                    verticalArrangement = Arrangement.spacedBy(12.dp),
                ) {
                    WatchHeader(target, state, onBack)
                    StatsLine(state.stats)
                    WatchControls(state, onBack)
                    state.error?.let { ErrorCard(it) }
                    EventLog(state.log)
                }
            }
        } else {
            Column(
                modifier = Modifier.fillMaxSize().verticalScroll(rememberScrollState()),
                verticalArrangement = Arrangement.spacedBy(12.dp),
            ) {
                WatchHeader(target, state, onBack)
                VideoPanel(state, Modifier.fillMaxWidth().aspectRatio(4f / 3f))
                StatsLine(state.stats)
                WatchControls(state, onBack)
                state.error?.let { ErrorCard(it) }
                EventLog(state.log)
            }
        }
    }
}

@Composable
private fun WatchHeader(target: WatchTarget, state: StreamState, onBack: () -> Unit) {
    Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
        TextButton(onClick = onBack, contentPadding = FlushStartPadding) { Text("‹ Machines") }
        Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
            Title(target.cameraName, Modifier.weight(1f))
            StatusChip(
                state.status.label,
                when (state.status) {
                    StreamStatus.Connected -> ColorOk
                    StreamStatus.Failed -> ColorBad
                    StreamStatus.Ended, StreamStatus.Idle -> ColorIdle
                    else -> ColorBusy
                },
            )
        }
        Text(
            text = target.machineName,
            style = MaterialTheme.typography.bodySmall,
            color = MaterialTheme.colorScheme.onSurfaceVariant,
            maxLines = 1,
            overflow = TextOverflow.Ellipsis,
        )
    }
}

@Composable
private fun WatchControls(state: StreamState, onBack: () -> Unit) {
    OutlinedButton(onClick = onBack, modifier = Modifier.fillMaxWidth().heightIn(min = 48.dp)) {
        Text(if (state.status.isActive) "Stop" else "Back to machines")
    }
}
