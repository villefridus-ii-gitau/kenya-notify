// Package ui embeds the standalone Kenya Notify Studio web dashboard.
package ui

import _ "embed"

// IndexHTML contains the Studio page.
//
//go:embed index.html
var IndexHTML string

// StudioJS contains the Studio's browser client.
//
//go:embed studio.js
var StudioJS string
