package main

import (
	"bytes"
	"flag"
	"fmt"
	"os"

	"hiromuraki.dev/content-service/media/internal/httpapi"
)

func main() {
	out := flag.String("out", "internal/httpapi/functions.json", "path to write the generated catalog")
	check := flag.Bool("check", false, "verify that the file is up to date instead of writing it")
	flag.Parse()
	if flag.NArg() != 0 {
		fail("unexpected positional arguments: %v", flag.Args())
	}

	data, err := httpapi.CatalogJSON()
	if err != nil {
		fail("encode catalog: %v", err)
	}
	if *check {
		current, err := os.ReadFile(*out)
		if err != nil {
			fail("read %s: %v", *out, err)
		}
		if !bytes.Equal(current, data) {
			fail("%s is out of date; run go generate ./internal/httpapi", *out)
		}
		return
	}
	if err := os.WriteFile(*out, data, 0o644); err != nil {
		fail("write %s: %v", *out, err)
	}
}

func fail(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "functionsgen: "+format+"\n", args...)
	os.Exit(1)
}
