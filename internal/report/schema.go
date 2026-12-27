package report

import "github.com/iishabakaev/goproof/report"

// Keep the wire types separate from the verifier's AST-backed records.
type (
	Status         = report.Status
	Document       = report.Document
	JSONBuild      = report.Build
	JSONSolver     = report.Solver
	JSONCounts     = report.Counts
	JSONPackage    = report.Package
	JSONFunction   = report.Function
	JSONSignature  = report.Signature
	JSONParameter  = report.Parameter
	JSONPosition   = report.Position
	JSONDiagnostic = report.Diagnostic
	JSONCondition  = report.Condition
	JSONGoal       = report.Goal
	JSONWitness    = report.Witness
	JSONFailure    = report.Failure
	JSONInput      = report.Input
	JSONBranch     = report.Branch
)

const (
	SchemaVersion = report.SchemaVersion
	Proven        = report.Proven
	Violated      = report.Violated
	Unknown       = report.Unknown
	Invalid       = report.Invalid
	Error         = report.Error
	Skipped       = report.Skipped
	NoTargets     = report.NoTargets
)
