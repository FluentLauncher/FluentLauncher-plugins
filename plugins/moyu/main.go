package main

import (
	"log"
	"os"

	"github.com/FluentLauncher/FluentLauncher-plugins/sdk"
)

func main() {
	log.SetOutput(os.Stderr)
	h := newMoyuHandler()
	defer h.Close()
	if err := pluginsdk.ServeFromManifest(h); err != nil {
		log.Fatal(err)
	}
}
