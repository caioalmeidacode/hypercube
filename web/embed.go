package web

import (
	"embed"
	"io/fs"
)

//go:embed app.css app.js fonts icons.js img index.html tesseract.js
var raw embed.FS

var Files fs.FS = stampedFS{raw}
