package httpx

import (
	"io/fs"
	"net/http"
)

// EmbeddedPage serves the browser client in root mounted at prefix (such as
// "/draft"), which it strips before looking up a file: routers like chi pass
// the full request path to a mounted handler. The bare prefix redirects to
// prefix+"/", keeping the query, so the page's relative asset links resolve
// under the prefix.
func EmbeddedPage(root fs.FS, prefix string) http.Handler {
	files := http.StripPrefix(prefix, http.FileServer(http.FS(root)))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == prefix {
			target := prefix + "/"
			if r.URL.RawQuery != "" {
				target += "?" + r.URL.RawQuery
			}
			http.Redirect(w, r, target, http.StatusMovedPermanently)
			return
		}
		files.ServeHTTP(w, r)
	})
}
