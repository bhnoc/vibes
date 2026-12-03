package main

import (
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

func TestSPAHandler_servesAssetsAndFallsBackWithoutLeavingTheFS(t *testing.T) {
	public := fstest.MapFS{
		"index.html":       {Data: []byte("<html>app</html>")},
		"assets/app.js":    {Data: []byte("console.log(1)")},
		"assets/style.css": {Data: []byte("body{}")},
	}
	handler := spaHandler(public)
	cases := map[string]string{
		"/":                    "<html>app</html>",
		"/assets/app.js":       "console.log(1)",
		"/inspector":           "<html>app</html>", // client-side route
		"/../../etc/passwd":    "<html>app</html>", // traversal: index, never the file
		"/assets/../../go.mod": "<html>app</html>",
		"/assets":              "<html>app</html>", // directory, not a listing
	}
	for url, want := range cases {
		t.Run(url, func(t *testing.T) {
			w := httptest.NewRecorder()
			req := httptest.NewRequest("GET", "/", nil)
			req.URL.Path = url // bypass client-side cleaning; the handler must cope
			handler(w, req)
			if got := strings.TrimSpace(w.Body.String()); got != want {
				t.Fatalf("GET %s = %q, want %q", url, got, want)
			}
		})
	}
}
