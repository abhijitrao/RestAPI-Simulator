// Package web holds the browser UI, embedded into the binary.
package web

import "embed"

// FS holds index.html, app.js and app.css.
//
//go:embed index.html app.js app.css
var FS embed.FS
