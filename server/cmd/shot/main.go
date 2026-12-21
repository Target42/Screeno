// shot macht aus einer Webseite ein Quer- und ein Hochkantbild.
//
// Aufruf im Verzeichnis server:
//
//	go run ./cmd/shot https://example.com
package main

import (
	"context"
	"flag"
	"fmt"
	"os"

	"screeno/server/internal/shot"
)

func main() {
	out := flag.String("out", ".", "Verzeichnis für die PNG-Dateien")
	name := flag.String("name", "", "Dateiname ohne Endung, sonst Host und Pfad")
	wait := flag.Duration("wait", shot.DefaultWait, "Pause nach dem Laden")
	timeout := flag.Duration("timeout", shot.DefaultTimeout, "Abbruch, wenn die Seite hängt")
	browser := flag.String("browser", "", "Pfad zu Chrome, Chromium oder Edge")
	flag.Usage = func() {
		fmt.Fprintf(os.Stderr, "Aufruf: shot [flags] URL\n")
		fmt.Fprintf(os.Stderr, "Schreibt name-quer.png und name-hoch.png.\n\n")
		flag.PrintDefaults()
	}
	flag.Parse()
	if flag.NArg() != 1 {
		flag.Usage()
		os.Exit(2)
	}

	page, err := shot.ParseURL(flag.Arg(0))
	if err != nil {
		fmt.Fprintln(os.Stderr, "Adresse fehlt oder ist keine http-Seite")
		os.Exit(2)
	}
	stem := *name
	if stem == "" {
		stem = shot.Stem(page)
	}

	ctx, cancel := context.WithTimeout(context.Background(), *timeout)
	defer cancel()
	res, err := shot.Capture(ctx, page.String(), shot.Options{
		Browser: *browser,
		Wait:    *wait,
		Timeout: *timeout,
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "aufnahme: %v\n", err)
		os.Exit(1)
	}
	land, port, err := shot.Write(*out, stem, res)
	if err != nil {
		fmt.Fprintf(os.Stderr, "schreiben: %v\n", err)
		os.Exit(1)
	}
	fmt.Println(land)
	fmt.Println(port)
}
