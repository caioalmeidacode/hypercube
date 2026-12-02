package web

import "embed"

//go:embed app.css app.js fonts icons.js img index.html tesseract.js
var Files embed.FS
