#!/usr/bin/env bash
# Shared deployment defaults (spec section 13). Override these environment variables when needed.
# SSH destination of RP1, the single runtime machine. Keep this in one place; override PI_SSH when needed.
PI_SSH_DEFAULT="zebul@192.168.0.213"
PI_DIR_DEFAULT="tmp"
PI_TARGET_DEFAULT="pi"
# Address clients use to reach RP1 (until the domain exists). Defaults to the host of PI_SSH.
PUBLIC_HOST_DEFAULT="${PI_SSH_DEFAULT#*@}"
# pi-signaling-server and pi-account-server ports.
PORT_DEFAULT="8080"
ACCOUNT_PORT_DEFAULT="8090"
