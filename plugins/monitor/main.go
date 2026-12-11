//go:build windows

package main

import (
	"fmt"
	"log"
	"os"

	"github.com/FluentLauncher/FluentLauncher-plugins/sdk"
)

func main() {
	log.SetOutput(os.Stderr)
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "--sensor-service":
			if err := runSensorService(); err != nil {
				log.Fatal(err)
			}
			return
		case "--install-pawnio":
			if err := runElevatedInstall(); err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(1)
			}
			return
		case "--uninstall-pawnio":
			if err := runElevatedUninstall(); err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(1)
			}
			return
		}
	}

	h := newMonitorHandler()
	defer h.Close()
	if err := pluginsdk.ServeFromManifest(h); err != nil {
		log.Fatal(err)
	}
}
