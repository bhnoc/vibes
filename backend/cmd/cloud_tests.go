package main

import (
	"flag"
	"io"
	"net/http"
	"os"
	"time"
)

var cloudTestsFile = flag.String("cloud-tests-file", "", "optional normalized cloud test snapshot JSON file")

func registerCloudTests() {
	if *cloudTestsFile == "" || *lockdownCaptureSources {
		http.HandleFunc("/api/cloud-tests", http.NotFound)
		return
	}
	http.Handle("GET /api/cloud-tests", cloudTestsHandler(*cloudTestsFile))
}

func cloudTestsHandler(path string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		file, err := os.Open(path)
		if err != nil && !os.IsNotExist(err) {
			http.Error(w, "cloud tests unavailable", http.StatusServiceUnavailable)
			return
		}
		var info os.FileInfo
		if file != nil {
			defer file.Close()
			info, err = file.Stat()
			if err != nil {
				http.Error(w, "cloud tests unavailable", http.StatusServiceUnavailable)
				return
			}
		}
		w.Header().Set("Content-Type", "application/json")
		if info == nil || time.Since(info.ModTime()) > 30*time.Minute {
			_, _ = io.WriteString(w, "[]\n")
			return
		}
		_, _ = io.Copy(w, file)
	}
}
