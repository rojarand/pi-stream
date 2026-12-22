package com.pistream.viewer.ui

import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.KeyboardActions
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.Button
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.focus.focusRequester
import androidx.compose.ui.text.TextRange
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.ImeAction
import androidx.compose.ui.text.input.TextFieldValue
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import com.pistream.viewer.api.Camera
import com.pistream.viewer.api.Machine
import com.pistream.viewer.auth.AuthState
import com.pistream.viewer.presentation.AppViewModel
import com.pistream.viewer.presentation.LiveStatus
import com.pistream.viewer.presentation.MachinePresence
import com.pistream.viewer.presentation.WatchTarget

private sealed interface Dialog {
    data class RenameMachine(val machine: Machine) : Dialog
    data class RemoveMachine(val machine: Machine) : Dialog
    data class RenameCamera(val camera: Camera) : Dialog
}

@Composable
internal fun MachinesScreen(viewModel: AppViewModel, account: AuthState.SignedIn, onWatch: (WatchTarget) -> Unit) {
    val home by viewModel.home.collectAsStateWithLifecycle()
    val live by viewModel.live.state.collectAsStateWithLifecycle()
    var dialog by remember { mutableStateOf<Dialog?>(null) }

    Column(Modifier.fillMaxSize().verticalScroll(rememberScrollState()), verticalArrangement = Arrangement.spacedBy(12.dp)) {
        Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
            Title("Pi Viewer", Modifier.weight(1f))
            when (live.status) {
                LiveStatus.Connected -> StatusChip("Connected", ColorOk)
                LiveStatus.Stopped -> StatusChip("Offline", ColorIdle)
                else -> StatusChip("Connecting", ColorBusy)
            }
        }
        Row(verticalAlignment = Alignment.CenterVertically) {
            Text(
                text = account.email,
                style = MaterialTheme.typography.bodySmall,
                color = MaterialTheme.colorScheme.onSurfaceVariant,
                maxLines = 1,
                overflow = TextOverflow.Ellipsis,
                modifier = Modifier.weight(1f),
            )
            TextButton(onClick = viewModel::signOut, contentPadding = FlushEndPadding) { Text("Sign out") }
        }
        if (live.status == LiveStatus.Reconnecting && live.error != null) {
            Text(
                text = "${live.error}. Reconnecting…",
                style = MaterialTheme.typography.bodySmall,
                color = ColorBusy,
            )
        }
        home.error?.let { ErrorCard(it) }

        Row(verticalAlignment = Alignment.CenterVertically) {
            Text("Machines", style = MaterialTheme.typography.titleMedium, modifier = Modifier.weight(1f))
            if (home.loading) CircularProgressIndicator(modifier = Modifier.size(18.dp), strokeWidth = 2.dp)
            TextButton(onClick = viewModel::reloadMachines, contentPadding = FlushEndPadding) { Text("Refresh") }
        }
        if (home.machines.isEmpty() && !home.loading) {
            Text(
                text = "No machines yet. Pair the Raspberry Pi (or another Linux computer) that runs pi-streamer.",
                style = MaterialTheme.typography.bodyMedium,
                color = MaterialTheme.colorScheme.onSurfaceVariant,
            )
        }
        home.machines.forEach { machine ->
            MachineCard(
                machine = machine,
                presence = viewModel.presenceOf(machine.id, live),
                onWatch = { camera -> onWatch(WatchTarget(machine.id, machine.name, camera.id, camera.name)) },
                onRename = { dialog = Dialog.RenameMachine(machine) },
                onRemove = { dialog = Dialog.RemoveMachine(machine) },
                onRenameCamera = { dialog = Dialog.RenameCamera(it) },
            )
        }
        OutlinedButton(onClick = viewModel::createPairingCode, modifier = Modifier.fillMaxWidth().heightIn(min = 48.dp)) {
            Text("Pair a machine")
        }
    }

    home.pairingCode?.let { code ->
        AlertDialog(
            onDismissRequest = viewModel::dismissPairingCode,
            title = { Text("Pair a machine") },
            text = {
                Column(verticalArrangement = Arrangement.spacedBy(12.dp)) {
                    Text(
                        text = code.code,
                        fontFamily = FontFamily.Monospace,
                        fontSize = 32.sp,
                        fontWeight = FontWeight.SemiBold,
                        textAlign = TextAlign.Center,
                        modifier = Modifier.fillMaxWidth(),
                    )
                    Text("Enter this code on the machine within 10 minutes, for example:")
                    Text(
                        text = "pi-streamer pair -code ${code.code}",
                        fontFamily = FontFamily.Monospace,
                        fontSize = 13.sp,
                        modifier = Modifier
                            .fillMaxWidth()
                            .clip(RoundedCornerShape(6.dp))
                            .background(MaterialTheme.colorScheme.surfaceVariant)
                            .padding(8.dp),
                    )
                    Text(
                        text = "The code works once. The machine never receives your password.",
                        style = MaterialTheme.typography.bodySmall,
                        color = MaterialTheme.colorScheme.onSurfaceVariant,
                    )
                }
            },
            confirmButton = { TextButton(onClick = viewModel::dismissPairingCode) { Text("Done") } },
        )
    }

    when (val d = dialog) {
        is Dialog.RenameMachine -> RenameDialog("Rename machine", d.machine.name, onDismiss = { dialog = null }) {
            viewModel.renameMachine(d.machine.id, it)
            dialog = null
        }

        is Dialog.RenameCamera -> RenameDialog("Rename camera", d.camera.name, onDismiss = { dialog = null }) {
            viewModel.renameCamera(d.camera.id, it)
            dialog = null
        }

        is Dialog.RemoveMachine -> AlertDialog(
            onDismissRequest = { dialog = null },
            title = { Text("Remove ${d.machine.name}?") },
            text = { Text("The machine is disconnected and its credential stops working. To use it again, pair it with a new code.") },
            confirmButton = {
                TextButton(onClick = {
                    viewModel.removeMachine(d.machine.id)
                    dialog = null
                }) { Text("Remove") }
            },
            dismissButton = { TextButton(onClick = { dialog = null }) { Text("Cancel") } },
        )

        null -> Unit
    }
}

@Composable
private fun MachineCard(
    machine: Machine,
    presence: MachinePresence,
    onWatch: (Camera) -> Unit,
    onRename: () -> Unit,
    onRemove: () -> Unit,
    onRenameCamera: (Camera) -> Unit,
) {
    Column(
        modifier = Modifier
            .fillMaxWidth()
            .clip(RoundedCornerShape(12.dp))
            .background(MaterialTheme.colorScheme.surfaceVariant)
            .padding(start = 16.dp, end = 8.dp, top = 12.dp, bottom = 8.dp),
        verticalArrangement = Arrangement.spacedBy(4.dp),
    ) {
        Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
            Dot(
                when (presence) {
                    MachinePresence.Online -> ColorOk
                    MachinePresence.Offline -> ColorBad
                    MachinePresence.Unknown -> ColorIdle
                },
            )
            Text(
                text = machine.name,
                style = MaterialTheme.typography.titleMedium,
                maxLines = 1,
                overflow = TextOverflow.Ellipsis,
                modifier = Modifier.weight(1f),
            )
        }
        Text(
            text = when (presence) {
                MachinePresence.Online -> "Online"
                MachinePresence.Offline -> machine.lastSeenAt?.let { "Offline · last seen ${formatTimestamp(it)}" } ?: "Offline"
                MachinePresence.Unknown -> "Status unknown (not connected to the signaling server)"
            },
            style = MaterialTheme.typography.bodySmall,
            color = MaterialTheme.colorScheme.onSurfaceVariant,
        )
        if (machine.cameras.isEmpty()) {
            Text(
                text = "No cameras reported yet.",
                style = MaterialTheme.typography.bodySmall,
                color = MaterialTheme.colorScheme.onSurfaceVariant,
                modifier = Modifier.padding(vertical = 8.dp),
            )
        }
        machine.cameras.forEach { camera ->
            HorizontalDivider(Modifier.padding(vertical = 4.dp, horizontal = 0.dp))
            // Cameras of an offline machine are unavailable (spec section 10).
            CameraRow(
                camera = camera,
                available = presence != MachinePresence.Offline && camera.isAvailable,
                onWatch = { onWatch(camera) },
                onRename = { onRenameCamera(camera) },
            )
        }
        Row(horizontalArrangement = Arrangement.End, modifier = Modifier.fillMaxWidth()) {
            TextButton(onClick = onRename) { Text("Rename machine") }
            TextButton(onClick = onRemove) { Text("Remove machine") }
        }
    }
}

@Composable
private fun CameraRow(camera: Camera, available: Boolean, onWatch: () -> Unit, onRename: () -> Unit) {
    Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(4.dp)) {
        Column(Modifier.weight(1f)) {
            Text(camera.name, style = MaterialTheme.typography.bodyLarge, maxLines = 1, overflow = TextOverflow.Ellipsis)
            Text(
                text = if (available) "Available" else "Unavailable",
                style = MaterialTheme.typography.bodySmall,
                color = if (available) MaterialTheme.colorScheme.onSurfaceVariant else ColorBad,
            )
        }
        TextButton(onClick = onRename) { Text("Rename") }
        Button(onClick = onWatch, enabled = available) { Text("Watch") }
    }
}

@Composable
private fun RenameDialog(title: String, current: String, onDismiss: () -> Unit, onConfirm: (String) -> Unit) {
    // The field is focused with the current name selected, so typing replaces it.
    var name by remember { mutableStateOf(TextFieldValue(current, selection = TextRange(0, current.length))) }
    val focus = remember { FocusRequester() }
    LaunchedEffect(Unit) { focus.requestFocus() }
    val valid = name.text.isNotBlank()
    AlertDialog(
        onDismissRequest = onDismiss,
        title = { Text(title) },
        text = {
            OutlinedTextField(
                value = name,
                onValueChange = { if (it.text.length <= 64) name = it },
                singleLine = true,
                keyboardOptions = KeyboardOptions(imeAction = ImeAction.Done),
                keyboardActions = KeyboardActions(onDone = { if (valid) onConfirm(name.text.trim()) }),
                modifier = Modifier.widthIn(min = 240.dp).focusRequester(focus),
            )
        },
        confirmButton = { TextButton(onClick = { onConfirm(name.text.trim()) }, enabled = valid) { Text("Save") } },
        dismissButton = { TextButton(onClick = onDismiss) { Text("Cancel") } },
    )
}

/** "2026-12-22T20:44:52.191211+01:00" -> "2026-12-22 20:44" (the server's local time). */
internal fun formatTimestamp(iso: String): String =
    if (iso.length >= 16 && iso[10] == 'T') iso.substring(0, 10) + " " + iso.substring(11, 16) else iso
