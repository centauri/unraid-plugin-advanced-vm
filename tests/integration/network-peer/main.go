// SPDX-License-Identifier: GPL-2.0-only
// Isolated acceptance peer. Run in a private network namespace without an uplink.
package main

import (
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"time"
)

func main() {
	address := flag.String("address", "", "IPv4 address in the isolated acceptance network")
	proof := flag.String("proof", "", "Expected acceptance response")
	flag.Parse()
	ip := net.ParseIP(*address)
	if ip == nil || ip.To4() == nil || !(ip.To4()[0] == 198 && ip.To4()[1] == 18) || len(*proof) < 8 || len(*proof) > 100 {
		os.Exit(64)
	}
	// The benchmark range is used by the lab, with no routes outside the simulator.
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/proof" || r.Method != "GET" {
			http.NotFound(w, r)
			return
		}
		log.Printf("proof=%s remote=%s", *proof, r.RemoteAddr)
		w.Header().Set("Content-Type", "text/plain")
		fmt.Fprintln(w, *proof)
	})
	server := http.Server{Addr: net.JoinHostPort(*address, "8080"), Handler: handler, ReadHeaderTimeout: 3 * time.Second, ReadTimeout: 5 * time.Second, WriteTimeout: 5 * time.Second, IdleTimeout: 5 * time.Second, MaxHeaderBytes: 4096}
	log.Fatal(server.ListenAndServe())
}
