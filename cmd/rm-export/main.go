/*
Command rm-export is a headless version of the app: it connects to the
reMarkable tablet over SSH (no USB cable, no web interface exposed on the
network) and exports notes/folders as PDF and/or .rmdoc.

Examples:

	# list the document tree
	rm-export -host 10.11.99.1 -list

	# export everything over wi-fi
	rm-export -host 192.168.1.42 -password "$RM_PASSWORD" -out ~/exports -all -pdf

	# export one folder as rmdoc instead
	rm-export -host remarkable.local -key ~/.ssh/id_ed25519 \
	    -path "Notes/Dashboards" -out ~/exports -rmdoc

	# fall back to the USB web interface
	rm-export -usb 10.11.99.1 -out ~/exports -all
*/
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"rm-exporter/backend"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}
}

func run() error {
	host := flag.String("host", env("RM_HOST", ""), "tablet hostname or IP for SSH mode (env RM_HOST)")
	port := flag.Int("port", 22, "SSH port")
	user := flag.String("user", env("RM_USER", "root"), "SSH user")
	password := flag.String("password", env("RM_PASSWORD", ""), "SSH password (env RM_PASSWORD)")
	keyPath := flag.String("key", "", "SSH private key file (instead of -password)")
	passphrase := flag.String("key-passphrase", "", "passphrase for -key")
	apiPort := flag.Int("api-port", 80, "port of the tablet's local export API")
	enableWebInterface := flag.Bool("enable-web-interface", true,
		"temporarily assign 10.11.99.1/32 to usb0 when the export API is not reachable")
	strictHostKey := flag.Bool("strict-host-key", false, "refuse host keys that are not in known_hosts")
	knownHosts := flag.String("known-hosts", "", "path to known_hosts (default ~/.ssh/known_hosts)")

	usbAddr := flag.String("usb", "", "use the USB web interface at this address instead of SSH")

	out := flag.String("out", ".", "directory to export into")
	pdf := flag.Bool("pdf", true, "export PDFs")
	rmdoc := flag.Bool("rmdoc", false, "export .rmdoc archives too")
	flatten := flag.Bool("flatten", false, "do not recreate the folder structure")
	timeout := flag.Int("timeout", 600, "per-file download timeout in seconds")
	all := flag.Bool("all", false, "export every document")
	pathPrefix := flag.String("path", "", "only export items whose path starts with this prefix")
	list := flag.Bool("list", false, "list documents and exit")
	flag.Parse()

	if !*all && *pathPrefix == "" && !*list {
		return fmt.Errorf("nothing selected: pass -all, -path <prefix> or -list")
	}

	cfg := backend.ConnectionConfig{Mode: backend.ModeSSH}
	if *usbAddr != "" {
		cfg.Mode = backend.ModeUSB
		cfg.Address = *usbAddr
	} else {
		if *host == "" {
			return fmt.Errorf("no tablet given: pass -host (SSH) or -usb <ip>")
		}
		cfg.SSH = backend.SSHConfig{
			Host:               *host,
			Port:               *port,
			User:               *user,
			Password:           *password,
			KeyPath:            *keyPath,
			Passphrase:         *passphrase,
			APIPort:            *apiPort,
			EnableWebInterface: *enableWebInterface,
			StrictHostKey:      *strictHostKey,
			KnownHostsPath:     *knownHosts,
		}
	}

	tablet, err := backend.Connect(cfg, func(format string, args ...any) {
		fmt.Printf("[connect] "+format+"\n", args...)
	})
	if err != nil {
		return err
	}
	defer tablet.Close()

	reader := backend.RmReader{}
	if err := reader.Read(tablet); err != nil {
		return fmt.Errorf("reading documents: %w", err)
	}

	selection := backend.NewFileSelection(reader.GetChildrenMap())

	if *list {
		printTree(&reader, "")
		return nil
	}

	if *all {
		selectAll(&selection, &reader, "")
	} else {
		selectByPrefix(&selection, &reader, "", *pathPrefix)
	}

	items := reader.GetCheckedFiles(&selection)
	if len(items) == 0 {
		return fmt.Errorf("no documents matched")
	}

	backend.SetExportLogger(
		func(ctx context.Context, format string, args ...any) {}, // info: keep the CLI quiet
		func(ctx context.Context, format string, args ...any) {}, // debug
	)

	export := backend.InitExport(context.Background(), backend.RmExportOptions{
		Pdf:               *pdf,
		Rmdoc:             *rmdoc,
		Location:          *out,
		PreserveDirStruct: !*flatten,
		TimeoutSeconds:    *timeout,
	}, items, tablet)

	failures := 0
	export.Export(
		func(item backend.DocInfo) {
			name := item.Id
			if item.DisplayPath != nil {
				name = *item.DisplayPath
			}
			fmt.Printf("→ %s\n", name)
		},
		func(item backend.DocInfo) {
			fmt.Printf("  done\n")
		},
		func(item backend.DocInfo, err error) {
			failures++
			name := item.Id
			if item.DisplayPath != nil {
				name = *item.DisplayPath
			}
			fmt.Fprintf(os.Stderr, "  failed: %s: %v\n", name, err)
		},
	)

	if failures > 0 {
		return fmt.Errorf("%d of %d items failed (re-run to resume from the first failure)", failures, len(items))
	}
	fmt.Printf("exported %d items to %s\n", len(items), *out)
	return nil
}

func printTree(reader *backend.RmReader, id backend.DocId) {
	items := reader.GetFolder(id)
	sort.Slice(items, func(i, j int) bool { return items[i].Name < items[j].Name })
	for _, item := range items {
		kind := "  "
		if item.IsFolder {
			kind = "📁"
		}
		indent := strings.Repeat("  ", len(item.TabletPath))
		fmt.Printf("%s%s %s  (%s)\n", indent, kind, item.Name, item.Id)
		if item.IsFolder {
			printTree(reader, item.Id)
		}
	}
}

func selectAll(selection *backend.FileSelection, reader *backend.RmReader, id backend.DocId) {
	for _, item := range reader.GetFolder(id) {
		if item.IsFolder {
			selection.Select(item.Id, true)
			selectAll(selection, reader, item.Id)
		}
	}
}

func selectByPrefix(selection *backend.FileSelection, reader *backend.RmReader, id backend.DocId, prefix string) {
	for _, item := range reader.GetFolder(id) {
		if item.IsFolder {
			selectByPrefix(selection, reader, item.Id, prefix)
			continue
		}
		path := strings.Join(item.TabletPath, "/")
		if strings.HasPrefix(path, prefix) || strings.HasPrefix(item.Name, filepath.Base(prefix)) {
			selection.Select(item.Id, true)
		}
	}
}

func env(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
