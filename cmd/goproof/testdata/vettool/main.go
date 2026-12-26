// Command vettool runs the GoProof analyzer under go vet in integration tests.
package main

import (
	"golang.org/x/tools/go/analysis/singlechecker"

	"github.com/iishabakaev/goproof"
)

func main() {
	singlechecker.Main(goproof.NewAnalyzer(goproof.DefaultTimeout))
}
