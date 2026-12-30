package main

import (
	"fmt"
	"os"

	"github.com/snapsechq/onprem-setup/snapsec-ctl/internal/commands"
	"github.com/snapsechq/onprem-setup/snapsec-ctl/internal/config"
)

func usage() {
	fmt.Print(`snapsec-ctl - Snapsec On-Premises CLI

Usage:
  snapsec-ctl <command> [flags]

Commands:
  install     Install Snapsec on-prem using a deployment token and start the heartbeat daemon
  enroll      Enroll an already-running instance with the Admin panel and start the heartbeat daemon
  upgrade     Upgrade Snapsec on-prem to the latest or specified release version
  rollback    Restore the previous backed-up configuration and restart services
  uninstall   Stop services, remove the systemd daemon, and clean up
  daemon      Run the heartbeat daemon (used by systemd)
  heartbeat   Send a single heartbeat to the Snapsec Admin service
  status      Show current configuration, daemon state, and container status
  version     Print snapsec-ctl version information

Flags:
  --generate-public-key   Write the embedded license public key to ./licensing_keys/license_public.pem
`)
}

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(1)
	}

	sub := os.Args[1]
	args := os.Args[2:]

	var err error
	switch sub {
	case "install":
		err = commands.Install(args)
	case "enroll":
		err = commands.Enroll(args)
	case "upgrade":
		err = commands.Upgrade(args)
	case "rollback":
		err = commands.Rollback(args)
	case "uninstall":
		err = commands.Uninstall(args)
	case "daemon":
		err = commands.Daemon(args)
	case "heartbeat":
		err = commands.Heartbeat(args)
	case "status":
		err = commands.Status(args)
	case "--generate-public-key", "generate-public-key":
		err = commands.GeneratePublicKey(args)
	case "version", "--version", "-v":
		fmt.Printf("snapsec-ctl %s (commit=%s, date=%s)\n", config.Version, config.Commit, config.Date)
	case "help", "--help", "-h":
		usage()
	default:
		fmt.Fprintf(os.Stderr, "Unknown command: %s\n\n", sub)
		usage()
		os.Exit(1)
	}

	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}
}
