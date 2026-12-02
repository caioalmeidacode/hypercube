package launcher

import (
	"net/http"
)

func ImageExt(data []byte) string {
	switch http.DetectContentType(data) {
	case "image/gif":
		return ".gif"
	case "image/png":
		return ".png"
	case "image/jpeg":
		return ".jpg"
	case "image/webp":
		return ".webp"
	}
	return ""
}
