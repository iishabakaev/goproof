// Package report defines the structured results of a GoProof check.
// The same types can decode JSON v1 from the goproof -json command.
package report

// SchemaVersion is the version of the JSON format emitted by GoProof.
const SchemaVersion = 1

// Status describes the outcome of a run, function or goal.
type Status string

const (
	Proven    Status = "Proven"    // All required checks succeeded.
	Violated  Status = "Violated"  // At least one counterexample was confirmed.
	Unknown   Status = "Unknown"   // A check was inconclusive or unsupported.
	Invalid   Status = "Invalid"   // The contract is malformed or inconsistent.
	Error     Status = "Error"     // Loading or verification failed.
	Skipped   Status = "Skipped"   // The function has no contract.
	NoTargets Status = "NoTargets" // No proof goals were selected.
)

// Document is a snapshot of a single run. Inspect diagnostics on the
// document, packages, functions and goals for details of a failed check.
type Document struct {
	Schema      int          `json:"schema"`
	GoProof     string       `json:"goproof"`
	Build       Build        `json:"build"`
	Solver      Solver       `json:"solver"`
	Status      Status       `json:"status"`
	Incomplete  bool         `json:"incomplete"`
	Diagnostics []Diagnostic `json:"diagnostics"`
	Counts      Counts       `json:"counts"`
	Packages    []Package    `json:"packages"`
}

// Proven reports whether this run completed with at least one goal and
// every goal proven. It does not authenticate or validate external JSON.
func (d Document) Proven() bool {
	return d.Status == Proven && !d.Incomplete && d.Counts.Goals > 0 &&
		d.Counts.Open == 0 && d.Counts.ByStatus[Proven] == d.Counts.Goals
}

// Build describes the selected Go target. Pointers are nil for unavailable fields.
type Build struct {
	Go       *string  `json:"go"`
	GOOS     *string  `json:"goos"`
	GOARCH   *string  `json:"goarch"`
	IntBits  *int     `json:"intBits"`
	Cgo      *bool    `json:"cgo"`
	GoFlags  *string  `json:"goFlags"`
	Tags     []string `json:"tags"`
	Patterns []string `json:"patterns"`
}

// Solver records the command, observed version and per-function time budget.
// Version is nil if no version was observed or the observations disagree.
type Solver struct {
	Name       string   `json:"name"`
	Version    *string  `json:"version"`
	Parameters []string `json:"parameters"`
	Budget     string   `json:"budget"`
}

// Counts summarizes functions and goals. ByStatus counts goals only.
// Open counts Unknown goals, including those in a violated function.
type Counts struct {
	Functions int            `json:"functions"`
	Annotated int            `json:"annotated"`
	Skipped   int            `json:"skipped"`
	Goals     int            `json:"goals"`
	Open      int            `json:"open"`
	ByStatus  map[Status]int `json:"byStatus"`
}

// Package describes one root package and the files selected for its build.
type Package struct {
	Path        string       `json:"path"`
	Files       []string     `json:"files"`
	Diagnostics []Diagnostic `json:"diagnostics"`
	Functions   []Function   `json:"functions"`
}

// Function records one declaration, its preconditions and its proof goals.
// Receiver is set only for methods. Signature may be nil for skipped or
// unsupported declarations.
type Function struct {
	Name        string       `json:"name"`
	Receiver    string       `json:"receiver,omitempty"`
	Pos         Position     `json:"pos"`
	Signature   *Signature   `json:"signature"`
	Status      Status       `json:"status"`
	Diagnostics []Diagnostic `json:"diagnostics"`
	Requires    []Condition  `json:"requires"`
	Goals       []Goal       `json:"goals"`

	// ExternalConstants means a directive depends on constants outside
	// the signature whose definitions are unavailable to offline comparison.
	ExternalConstants bool `json:"externalConstants,omitempty"`

	// BuiltinBooleans confirms that a self-contained contract uses the
	// predeclared true or false. Without this confirmation a free occurrence
	// could have lost its package binding in an older JSON client.
	BuiltinBooleans bool `json:"builtinBooleans,omitempty"`
}

// Signature describes the inputs and named results of a function.
// Exactly one form is present. Result holds a single result, while Results
// lists two or more results in declaration order.
type Signature struct {
	Inputs  []Parameter `json:"inputs"`
	Result  Parameter   `json:"result,omitzero"`
	Results []Parameter `json:"results,omitempty"`
}

// Parameter is a named input or result.
type Parameter struct {
	Name string `json:"name"`
	Type string `json:"type"`
}

// Position identifies a physical source location within a package.
// File is the base name. Line and Byte (the byte column) start at one.
type Position struct {
	File string `json:"file"`
	Line int    `json:"line"`
	Byte int    `json:"byte"`
}

// Diagnostic describes a problem at the run, package, function or goal level.
// Pos may be nil. Only path diagnostics set PathIndex (zero-based) and Status.
type Diagnostic struct {
	Message   string    `json:"message"`
	Pos       *Position `json:"pos"`
	PathIndex *int      `json:"pathIndex,omitempty"`
	Status    Status    `json:"status,omitempty"`
}

// Condition pairs the source text of a predicate with its position.
type Condition struct {
	Expr string   `json:"expr"`
	Pos  Position `json:"pos"`
}

// Goal is one ensures clause or a safe directive. Kind is "safe" and
// Expr is empty for a safety goal. Ordinary goals omit Kind. A violated
// goal has at least one independently replayed counterexample.
type Goal struct {
	Condition
	Kind        string       `json:"kind,omitempty"`
	Status      Status       `json:"status"`
	Diagnostics []Diagnostic `json:"diagnostics"`
	Witnesses   []Witness    `json:"witnesses"`
}

// Witness describes a confirmed counterexample, including the branch decisions
// in execution order. A single Result uses the representation of [Input.Value].
// For two or more results it is a []any in [Signature.Results] order,
// with each element represented like [Input.Value].
type Witness struct {
	Inputs   []Input  `json:"inputs"`
	Branches []Branch `json:"branches"`
	// A failure in the body has no return position or result.
	ReturnPos Position `json:"returnPos,omitzero"`
	Result    any      `json:"result,omitempty"`
	Failure   *Failure `json:"failure,omitempty"`
}

// Failure identifies a nilDereference, indexOutOfRange or negativeLength.
// Indices, lengths and zero-based loop iterations are exact decimal strings.
type Failure struct {
	Phase     string   `json:"phase"`
	Kind      string   `json:"kind"`
	Pos       Position `json:"pos"`
	Index     string   `json:"index,omitempty"`
	Length    string   `json:"length,omitempty"`
	Iteration string   `json:"iteration,omitempty"`
}

// Input gives the value of one parameter in a counterexample.
// Value is a bool, a signed decimal string for an int, or a quoted Go
// string literal (decode with strconv.Unquote to recover the original bytes).
// Structures use []Input in field declaration order, recursively. In JSON
// these are arrays of {name, value} objects. Nil is {"nil":true}. A pointer
// holds {"pointee":value}. A slice holds a decimal "length" and "elements",
// an array of observed entries in increasing decimal index (name) order.
// Unobserved cells can be filled with zero values.
type Input struct {
	Name  string `json:"name"`
	Value any    `json:"value"`
}

// Branch records whether the condition of an if statement evaluated to true.
type Branch struct {
	Condition
	Taken bool `json:"taken"`
}
