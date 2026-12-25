// Command vettool runs the GoProof analyzer under go vet in integration tests.
package main

import (
	"time"

	"golang.org/x/tools/go/analysis/singlechecker"

	"github.com/iishabakaev/goproof/internal/analyzer"
)

func main() {
	singlechecker.Main(analyzer.New(30*time.Second, nil))
}
