package com.pistream.viewer.ui

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.text.input.rememberTextFieldState
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.Button
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedSecureTextField
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalFocusManager
import androidx.compose.ui.text.input.ImeAction
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.unit.dp
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import com.pistream.viewer.auth.AuthState
import com.pistream.viewer.presentation.AppViewModel

@Composable
internal fun SignInScreen(viewModel: AppViewModel, state: AuthState.SignedOut) {
    val form by viewModel.signIn.collectAsStateWithLifecycle()
    var email by remember(state.lastEmail) { mutableStateOf(state.lastEmail) }
    val password = rememberTextFieldState()
    var createAccount by remember { mutableStateOf(false) }
    val focusManager = LocalFocusManager.current
    val submit = {
        focusManager.clearFocus()
        viewModel.signIn(email, password.text.toString(), createAccount)
    }

    Box(Modifier.fillMaxSize().verticalScroll(rememberScrollState()), contentAlignment = Alignment.TopCenter) {
        Column(
            modifier = Modifier.widthIn(max = 420.dp).fillMaxWidth(),
            verticalArrangement = Arrangement.spacedBy(12.dp),
        ) {
            Title("Pi Viewer")
            Text(
                text = if (createAccount) {
                    "Create an account to pair your cameras and watch them from anywhere."
                } else {
                    "Sign in to watch the cameras of your machines."
                },
                style = MaterialTheme.typography.bodyMedium,
                color = MaterialTheme.colorScheme.onSurfaceVariant,
            )
            OutlinedTextField(
                value = email,
                onValueChange = { email = it },
                label = { Text("Email") },
                singleLine = true,
                enabled = !form.busy,
                keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Email, autoCorrectEnabled = false, imeAction = ImeAction.Next),
                modifier = Modifier.fillMaxWidth(),
            )
            OutlinedSecureTextField(
                state = password,
                label = { Text("Password") },
                supportingText = if (createAccount) {
                    { Text("At least 10 characters") }
                } else {
                    null
                },
                enabled = !form.busy,
                keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Password, imeAction = ImeAction.Go),
                onKeyboardAction = { if (!form.busy) submit() },
                modifier = Modifier.fillMaxWidth(),
            )
            Button(
                onClick = submit,
                enabled = !form.busy && email.isNotBlank() && password.text.isNotEmpty(),
                modifier = Modifier.fillMaxWidth().heightIn(min = 48.dp),
            ) {
                if (form.busy) {
                    CircularProgressIndicator(modifier = Modifier.size(20.dp), strokeWidth = 2.dp)
                } else {
                    Text(if (createAccount) "Create account" else "Sign in")
                }
            }
            TextButton(
                onClick = { createAccount = !createAccount },
                enabled = !form.busy,
                modifier = Modifier.align(Alignment.CenterHorizontally),
            ) {
                Text(if (createAccount) "I already have an account" else "Create an account")
            }
            (form.error ?: state.message)?.let { ErrorCard(it) }
        }
    }
}
