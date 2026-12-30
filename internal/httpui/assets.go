package httpui

import (
	"embed"
	"net/http"
)

//go:embed dist/index.html dist/app.js dist/app.css
var assets embed.FS

// 只响应明确列出的内嵌文件，不把浏览器路径交给本机文件系统。
func serveAsset(w http.ResponseWriter, path string) {
	var file, kind string
	switch path {
	case "/":
		file, kind = "dist/index.html", "text/html"
	case "/app.js":
		file, kind = "dist/app.js", "text/javascript"
	case "/app.css":
		file, kind = "dist/app.css", "text/css"
	default:
		fail(w, 404, "missing")
		return
	}
	data, err := assets.ReadFile(file)
	if err != nil {
		fail(w, 500, "missing_asset")
		return
	}
	w.Header().Set("Content-Type", kind+"; charset=utf-8")
	// 静态文件断连只结束本次传输，资源可重新读取。
	if _, err := w.Write(data); err != nil {
		return
	}
}
