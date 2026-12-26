package check

import (
	"runtime/debug"
	"testing"
)

func TestModuleVersion(t *testing.T) {
	target := debug.Module{Path: "github.com/iishabakaev/goproof", Version: "v0.2.0"}
	host := debug.Module{Path: "example.org/application", Version: "v1.2.3"}
	info := debug.BuildInfo{Main: target}
	if got := moduleVersion(&info); got != target.Version {
		t.Fatal(got)
	}
	info.Main = host
	if got := moduleVersion(&info); got != "(devel)" {
		t.Fatal(got)
	}
	info.Deps = []*debug.Module{{Path: "example.org/other"}, &target}
	if got := moduleVersion(&info); got != target.Version {
		t.Fatal(got)
	}
	target.Replace = &debug.Module{Path: "../local"}
	if got := moduleVersion(&info); got != "(devel)" {
		t.Fatal(got)
	}
	target.Replace = &debug.Module{Path: target.Path, Version: "v0.3.0"}
	if got := moduleVersion(&info); got != target.Replace.Version {
		t.Fatal(got)
	}
}
