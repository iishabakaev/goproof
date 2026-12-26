package report_test

import (
	"testing"

	"github.com/iishabakaev/goproof/report"
)

func TestProven(t *testing.T) {
	d := report.Document{Status: report.Proven}
	if d.Proven() {
		t.Fatal("empty report passed")
	}
	d.Counts = report.Counts{Goals: 2, ByStatus: map[report.Status]int{report.Proven: 1}}
	if d.Proven() {
		t.Fatal("missing proof passed")
	}
	d.Counts.ByStatus[report.Proven]++
	if !d.Proven() {
		t.Fatal("complete proof failed")
	}
	d.Incomplete = true
	if d.Proven() {
		t.Fatal("incomplete report passed")
	}
	d.Incomplete = false
	d.Counts.Open = 1
	if d.Proven() {
		t.Fatal("open goal passed")
	}
	d.Counts.Open = 0
	for _, status := range []report.Status{"", report.Invalid, report.Unknown, report.Error, report.Violated, report.Skipped, report.NoTargets} {
		d.Status = status
		if d.Proven() {
			t.Errorf("%q passed", status)
		}
	}
}
