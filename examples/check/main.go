// Command check demonstrates how to require a proof in a Go application.
// From the repository root, run go run ./examples/check ./examples/allocate.
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"

	"github.com/iishabakaev/goproof"
)

func main() {
	doc, err := goproof.Check(context.Background(), goproof.Config{}, os.Args[1:]...)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("%s (%d goals)\n", doc.Status, doc.Counts.Goals)
	if !doc.Proven() {
		if err := json.NewEncoder(os.Stderr).Encode(doc); err != nil {
			log.Fatal(err)
		}
		os.Exit(1)
	}
}
