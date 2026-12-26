//go:build unix && gcl_e2e

package main

import "testing"

func TestCustomGCLSources(t *testing.T) {
	testSources(t, true)
}
