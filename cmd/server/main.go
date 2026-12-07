package main

import (
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"time"
)

const version = "0.1.0"

var startedAt = time.Now()

func main() {
	home, _ := os.UserHomeDir()
	addr := flag.String("addr", "127.0.0.1:8090", "address to listen on")
	dataDir := flag.String("data", filepath.Join(home, ".wdt-mcp"), "folder for settings and keys")
	flag.Parse()

	st, err := openStore(*dataDir)
	if err != nil {
		log.Fatalf("cannot open the data folder: %v", err)
	}
	app := &App{store: st, addr: *addr, logins: map[string][]time.Time{}}
	mux := http.NewServeMux()
	app.routes(mux)

	st.logf("info", "WDT MCP Server %s started on %s (%s)", version, *addr, runtime.Version())
	fmt.Printf("WDT MCP Server %s is running at http://%s\n", version, *addr)

	srv := &http.Server{
		Addr:              *addr,
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       120 * time.Second,
	}
	log.Fatal(srv.ListenAndServe())
}
