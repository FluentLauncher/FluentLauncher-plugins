package main

import (
	"log"
	"os"

	"github.com/FluentLauncher/FluentLauncher-plugins/sdk"
)

func main() {
	// Logs must go to stderr only so stdout stays strictly reserved for JSON-RPC frames.
	log.SetOutput(os.Stderr)
	if err := pluginsdk.ServeFromManifest(newEnglishPlugin()); err != nil {
		log.Fatal(err)
	}
}
