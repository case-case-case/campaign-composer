package httpapi

import (
	"bytes"
	"io/fs"
	"net/http"
	"path"
	"regexp"
	"strings"
	"time"
)

// noApp is what a browser gets as long as no web app is built.
const noApp = "Web arayüzü henüz hazır değil. API /api altında çalışıyor.\n"

// hashed is a file that Vite has named after its content, so the name changes
// whenever the content does.
var hashed = regexp.MustCompile(`^assets/.+-[A-Za-z0-9_-]{8}(\.[a-z0-9]+)+$`)

// static serves a file of the web app. Any other path is a page of the app, which
// finds out itself which one.
func (a *api) static(w http.ResponseWriter, r *http.Request) error {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		return noRoute(w, r)
	}
	name := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
	data, ok := a.readFile(name)
	if !ok {
		name = "index.html"
		data, ok = a.readFile(name)
	}
	cache := "no-store"
	if hashed.MatchString(name) {
		cache = "public, max-age=31536000, immutable"
	}
	w.Header().Set("Cache-Control", cache)
	if !ok {
		name, data = "missing.txt", []byte(noApp)
	}
	http.ServeContent(w, r, name, time.Time{}, bytes.NewReader(data))
	return nil
}

// readFile says no for a folder and for a hidden file such as .gitkeep.
func (a *api) readFile(name string) ([]byte, bool) {
	if a.Web == nil || strings.HasPrefix(path.Base(name), ".") {
		return nil, false
	}
	data, err := fs.ReadFile(a.Web, name)
	return data, err == nil
}
