package report

// Document is the JSON v1 wire format. Arrays are always present, even when
// empty. Only methods carry receiver, and only path issues carry pathIndex
// and status in diagnostics.
type Document struct {
	Schema      int              `json:"schema"`
	GoProof     string           `json:"goproof"`
	Build       JSONBuild        `json:"build"`
	Solver      JSONSolver       `json:"solver"`
	Status      Status           `json:"status"`
	Incomplete  bool             `json:"incomplete"`
	Diagnostics []JSONDiagnostic `json:"diagnostics"`
	Counts      JSONCounts       `json:"counts"`
	Packages    []JSONPackage    `json:"packages"`
}

const SchemaVersion = 1

type JSONBuild struct {
	Go       *string  `json:"go"`
	GOOS     *string  `json:"goos"`
	GOARCH   *string  `json:"goarch"`
	IntBits  *int     `json:"intBits"`
	Cgo      *bool    `json:"cgo"`
	GoFlags  *string  `json:"goFlags"`
	Tags     []string `json:"tags"`
	Patterns []string `json:"patterns"`
}

type JSONSolver struct {
	Name       string   `json:"name"`
	Version    *string  `json:"version"`
	Parameters []string `json:"parameters"`
	Budget     string   `json:"budget"`
}

type JSONCounts struct {
	Functions int            `json:"functions"`
	Annotated int            `json:"annotated"`
	Skipped   int            `json:"skipped"`
	Goals     int            `json:"goals"`
	Open      int            `json:"open"`
	ByStatus  map[Status]int `json:"byStatus"`
}

type JSONPackage struct {
	Path        string           `json:"path"`
	Files       []string         `json:"files"`
	Diagnostics []JSONDiagnostic `json:"diagnostics"`
	Functions   []JSONFunction   `json:"functions"`
}

type JSONFunction struct {
	Name        string           `json:"name"`
	Receiver    string           `json:"receiver,omitempty"`
	Pos         JSONPosition     `json:"pos"`
	Signature   *JSONSignature   `json:"signature"`
	Status      Status           `json:"status"`
	Diagnostics []JSONDiagnostic `json:"diagnostics"`
	Requires    []JSONCondition  `json:"requires"`
	Goals       []JSONGoal       `json:"goals"`
}

type JSONSignature struct {
	Inputs []JSONParameter `json:"inputs"`
	Result JSONParameter   `json:"result"`
}

type JSONParameter struct {
	Name string `json:"name"`
	Type string `json:"type"`
}

type JSONPosition struct {
	File string `json:"file"`
	Line int    `json:"line"`
	Byte int    `json:"byte"`
}

type JSONDiagnostic struct {
	Message   string        `json:"message"`
	Pos       *JSONPosition `json:"pos"`
	PathIndex *int          `json:"pathIndex,omitempty"`
	Status    Status        `json:"status,omitempty"`
}

type JSONCondition struct {
	Expr string       `json:"expr"`
	Pos  JSONPosition `json:"pos"`
}

type JSONGoal struct {
	JSONCondition
	Status      Status           `json:"status"`
	Diagnostics []JSONDiagnostic `json:"diagnostics"`
	Witnesses   []JSONWitness    `json:"witnesses"`
}

type JSONWitness struct {
	Inputs    []JSONInput  `json:"inputs"`
	Branches  []JSONBranch `json:"branches"`
	ReturnPos JSONPosition `json:"returnPos"`
	Result    any          `json:"result"` // bool or signed decimal string
}

type JSONInput struct {
	Name  string `json:"name"`
	Value any    `json:"value"` // bool or signed decimal string
}

type JSONBranch struct {
	JSONCondition
	Taken bool `json:"taken"`
}
