// Command genschema writes the protocol JSON Schema files. Run from agent/:
//
//	go run ./proto/schemagen/cmd/genschema
package main

import (
	"flag"
	"log"
	"os"
	"path/filepath"

	"go.cloud.me/test-agent/proto/schemagen"
)

func main() {
	dir := flag.String("dir", "proto/schema", "output directory")
	flag.Parse()
	all, err := schemagen.Schemas()
	if err != nil {
		log.Fatal(err)
	}
	if err := os.MkdirAll(*dir, 0o755); err != nil {
		log.Fatal(err)
	}
	old, _ := filepath.Glob(filepath.Join(*dir, "*.json"))
	for _, p := range old {
		if _, keep := all[filepath.Base(p)]; !keep {
			if err := os.Remove(p); err != nil {
				log.Fatal(err)
			}
		}
	}
	for name, b := range all {
		if err := os.WriteFile(filepath.Join(*dir, name), b, 0o644); err != nil {
			log.Fatal(err)
		}
	}
	log.Printf("wrote %d schema files to %s", len(all), *dir)
}
