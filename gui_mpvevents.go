// Copyright 2023 The ostui Authors
// SPDX-License-Identifier: GPL-3.0-only

package main

import "ser1.net/ostui/mpvplayer"

// SendEvent sends an event to mpv
func (ui *UI) SendEvent(event mpvplayer.UiEvent) {
	ui.mpvEvents <- event
}
