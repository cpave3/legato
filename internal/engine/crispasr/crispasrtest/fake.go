// Package crispasrtest is a fake CrispASR server, for tests of the
// supervisor and of Legato's local transcription. A test binary runs itself
// as the fake: its TestMain calls Serve first, which acts as the server and
// exits when CRISPASR_FAKE is set, and returns otherwise.
//
// CRISPASR_FAKE says how it behaves: ok serves GET /health and POST
// /v1/audio/transcriptions (answering "fake <language>"); fail prints a
// line and exits 3 at once; die serves for CRISPASR_FAKE_MS milliseconds,
// then exits 9. CRISPASR_FAKE_ARGS, when set, names a file it writes its
// arguments to.
package crispasrtest

import (
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"
)

// Serve acts as the fake server and exits when CRISPASR_FAKE is set.
func Serve() {
	mode := os.Getenv("CRISPASR_FAKE")
	if mode == "" {
		return
	}
	os.Exit(serve(mode, os.Args[1:]))
}

// Script is a crispasr that runs bin (a test binary whose TestMain calls
// Serve) as the fake in mode: a shell script, for a runtime tarball.
func Script(bin, mode string) string {
	return "#!/bin/sh\nCRISPASR_FAKE=" + mode + " exec '" + strings.ReplaceAll(bin, "'", `'\''`) + "' \"$@\"\n"
}

func serve(mode string, args []string) int {
	if f := os.Getenv("CRISPASR_FAKE_ARGS"); f != "" {
		_ = os.WriteFile(f, []byte(strings.Join(args, " ")), 0o600)
	}
	if mode == "fail" {
		fmt.Println("ggml_vulkan: no Vulkan devices found")
		return 3
	}
	port := ""
	for i, a := range args {
		if a == "--port" && i+1 < len(args) {
			port = args[i+1]
		}
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, `{"status":"ok"}`) })
	mux.HandleFunc("POST /v1/audio/transcriptions", func(w http.ResponseWriter, r *http.Request) {
		_, _ = fmt.Fprintf(w, `{"text":"fake %s"}`, r.FormValue("language"))
	})
	fmt.Println("repack: repack tensor x")
	fmt.Println("crispasr-server: listening")
	if mode == "die" {
		ms, _ := strconv.Atoi(os.Getenv("CRISPASR_FAKE_MS"))
		go func() { time.Sleep(time.Duration(ms) * time.Millisecond); fmt.Println("boom"); os.Exit(9) }()
	}
	if err := http.ListenAndServe("127.0.0.1:"+port, mux); err != nil {
		fmt.Println(err)
		return 1
	}
	return 0
}
