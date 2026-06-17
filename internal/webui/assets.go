package webui

import (
	"embed"
	"net/http"
)

//go:embed assets/*
var assets embed.FS

func NewAssetHandler() http.Handler {
	files := http.FileServer(http.FS(assets))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", http.MethodGet)
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}

		http.StripPrefix("/ui/", files).ServeHTTP(w, r.WithContext(r.Context()))
	})
}
