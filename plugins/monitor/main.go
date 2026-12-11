//go:build windows

package main

import (
	"log"
	"os"

	"github.com/FluentLauncher/FluentLauncher-plugins/sdk"
)

func main() {
	log.SetOutput(os.Stderr)
	h := newMonitorHandler()
	defer h.Close()
	if err := pluginsdk.ServeFromManifest(h); err != nil {
		log.Fatal(err)
	}
}
