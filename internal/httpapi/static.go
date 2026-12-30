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

// hashPattern is how Vite names the files that it builds: in assets/, with eight
// characters of a hash at the end, such as index-DiwrgTda.js.
var hashPattern = regexp.MustCompile(`^assets/.+-([A-Za-z0-9_-]{8})(\.[a-z0-9]+)+$`)

// hashed reports whether the name changes whenever the content does. An ordinary
// name can end in eight characters too, such as my-document.svg, so the hash has
// to have both small and capital letters. That leaves out about 3% of the real
// ones, which are then loaded again each time. "my-Document.svg" in assets/ would
// still be taken for one, so files of our own don't belong there.
func hashed(name string) bool {
	match := hashPattern.FindStringSubmatch(name)
	return match != nil && match[1] != strings.ToLower(match[1]) && match[1] != strings.ToUpper(match[1])
}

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
	if hashed(name) {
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
