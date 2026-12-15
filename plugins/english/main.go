package main

import (
	"log"
	"os"

	"github.com/FluentLauncher/FluentLauncher-plugins/sdk"
)

func main() {
	// Logs must go to stderr only so stdout stays strictly reserved for JSON-RPC frames.
	log.SetOutput(os.Stderr)
	p := newEnglishPlugin()
	p.StartScreenSelection()
	defer p.Close()
	if err := pluginsdk.ServeFromManifest(p); err != nil {
		log.Fatal(err)
	}
}
