# Verify an AudioPlan

An encoder needs the sample count **after resampling and before
padding**. Measuring too early counts samples at the input rate.
Measuring too late includes the padding. How can you catch either
mistake before starting a process?

Build a plan in plain Go. Store each operation in an ordered slot,
then let a separate adapter translate the plan into filters. Give
contracts to the functions that decide the steps and check the
reported output. You can now verify those decisions without FFmpeg,
files or third-party Go dependencies.

## Run the example

Use Go 1.26+ and [GoProof v1.1.0 with Z3](quickstart.md#single-file-cli-with-z3)
on `PATH` as `goproof`. If you already have Z3, install the smaller CLI.

<!-- # check install exit=0 expect=ok -->
```sh
go install github.com/iishabakaev/goproof/cmd/goproof@latest
```

In an empty directory outside a Go workspace, copy the
[source](../../examples/audioplan/plan.go) and
[Go tests](../../examples/audioplan/plan_test.go) from the module cache.
Run each block separately in a POSIX shell. Keep `plan.orig` for the
edits below.

<!-- # check prepare-audio exit=0 expect=ok -->
```sh
go mod init example.org/audioplan
module=github.com/iishabakaev/goproof@latest
go mod download "$module"
src=$(go list -m -f '{{.Dir}}' "$module")
cp "$src/examples/audioplan/plan_test.go" .
cat "$src/examples/audioplan/plan.go" > plan.orig
cp plan.orig plan.go
```

<!-- # check audio-tests exit=0 expect=audio-tests -->
```sh
go test -count=1 -v .
```

<!-- # check audio386 exit=0 expect=audio -->
```sh
GOOS=linux GOARCH=386 CGO_ENABLED=0 goproof .
```

<!-- # check audio64 exit=0 expect=audio -->
```sh
GOOS=linux GOARCH=amd64 CGO_ENABLED=0 goproof .
```

Expect three passing Go tests on the host. Each target has **12 proven
goals** and exit 0. Check the per-function lines for two goals on
`padding`, eight on `BuildPlan` and two on `Matches`. The summary counts
functions and should read `summary: Proven functions=3 open=0 incomplete=false`.

## Describe the output

Here is the complete `plan.go` in four parts. The example uses `"LR"`
and `"RL"` as labels for two channel orders. `SourceLayout` describes
the input. `Layout` is the requested order in the output.

```go
// Package audioplan models a sequence of audio operations without running an encoder.
package audioplan

type Codec string

const (
	Opus Codec = "opus"
	EAC3 Codec = "eac3"
)

type Profile struct {
	Version, Rate, Channels int
	Codec                   Codec
	SourceLayout, Layout    string
}

type Stream struct {
	Codec          Codec
	Rate, Channels int
	ChannelLayout  string
}

// AudioPlan lists operations in execution order. An empty slot is skipped.
type AudioPlan struct {
	Output                       Stream
	First, Second, Third, Fourth string
	PadSamples                   int
}
```

For a two-channel input at 44,100 Hz in order `"LR"`, consider two
version 1 profiles at 48,000 Hz. Both specify `SourceLayout: "LR"`.

| Request | Steps in order | Padding |
| --- | --- | --- |
| EAC3, `"RL"` | remap → resample → measure → apad | 256 samples |
| Opus, `"LR"` | resample → measure | 0 samples |

## Build the plan

The helper only accepts the two supported codecs. On Opus it returns
an empty final slot. On EAC3 it supplies both the operation and its
sample count.

```go
//proof:requires codec == Opus || codec == EAC3
//proof:ensures codec != EAC3 || (op == "apad" && samples == 256)
//proof:ensures codec != Opus || (op == "" && samples == 0)
func padding(codec Codec) (op string, samples int) {
	if codec == EAC3 {
		return "apad", 256
	}
	return "", 0
}
```

`BuildPlan` takes **any** profile and input stream. Put the validation
rule in `ensures` so the proof covers both acceptance and rejection.
The first goal uses equality. A function that rejects every request
would fail it. Keep each directive on one source line.

```go
//proof:ensures ok == (p.Version == 1 && (p.Codec == Opus || p.Codec == EAC3) && p.Rate == 48000 && p.Channels > 0 && p.Channels == src.Channels && p.SourceLayout == src.ChannelLayout)
//proof:ensures !ok || (plan.Output.Codec == p.Codec && plan.Output.Rate == p.Rate && plan.Output.Channels == p.Channels && plan.Output.ChannelLayout == p.Layout)
//proof:ensures !ok || (p.SourceLayout != p.Layout && plan.First == "remap") || (p.SourceLayout == p.Layout && plan.First == "")
//proof:ensures !ok || (plan.Second == "resample" && plan.Third == "measure")
//proof:ensures !ok || p.Codec != EAC3 || (plan.Fourth == "apad" && plan.PadSamples == 256)
//proof:ensures !ok || p.Codec != Opus || (plan.Fourth == "" && plan.PadSamples == 0)
//proof:ensures ok || (plan.First == "" && plan.Second == "" && plan.Third == "" && plan.Fourth == "" && plan.PadSamples == 0)
//proof:ensures ok || (plan.Output.Codec == "" && plan.Output.Rate == 0 && plan.Output.Channels == 0 && plan.Output.ChannelLayout == "")
func BuildPlan(p Profile, src Stream) (plan AudioPlan, ok bool) {
	if p.Version != 1 || (p.Codec != Opus && p.Codec != EAC3) || p.Rate != 48000 ||
		p.Channels <= 0 || p.Channels != src.Channels || p.SourceLayout != src.ChannelLayout {
		return AudioPlan{}, false
	}
	plan.Output = Stream{p.Codec, p.Rate, p.Channels, p.Layout}
	if p.SourceLayout != p.Layout {
		plan.First = "remap"
	}
	plan.Second, plan.Third = "resample", "measure"
	plan.Fourth, plan.PadSamples = padding(p.Codec)
	return plan, true
}
```

1. The input must have as many channels as the profile, and the count
   must be positive. Two equal counts of −1 still fail. The profile
   sets the **output** rate. The input rate and input codec are unrestricted.
2. Compare `src.ChannelLayout` with `p.SourceLayout`. Comparing it with
   `p.Layout` would reject the first row of the table. The first slot
   requests a remap exactly when the two layouts differ.
3. Every accepted plan puts resampling second and measurement third.
   The guard establishes the precondition of `padding` before the call.
   Only EAC3 adds a fourth operation. The last two goals require a
   zero plan on rejection.

## Check the output stream

After an accepted plan, pass the observed streams and `plan.Output`
to `Matches`. It checks exactly one stream, including its **target**
layout. Both the body and the contract guard the index. A nil slice,
an empty slice and two identical streams must all give `false`.

```go
//proof:safe
//proof:ensures ok == (len(out) == 1 && out[0].Codec == want.Codec && out[0].Rate == want.Rate && out[0].Channels == want.Channels && out[0].ChannelLayout == want.ChannelLayout)
func Matches(out []Stream, want Stream) (ok bool) {
	if len(out) != 1 {
		return false
	}
	s := out[0]
	return s.Codec == want.Codec && s.Rate == want.Rate &&
		s.Channels == want.Channels && s.ChannelLayout == want.ChannelLayout
}
```

`//proof:safe` makes safety visible as a separate goal. The `ensures`
goal also requires a normal return. To break both, move `s := out[0]`
above `if len(out) != 1 {`. Run `goproof -json .`. Expect exit 1 and
two `Violated` goals. Each witness reports `indexOutOfRange` in phase
`body` with index 0 and length 0. It has no `returnPos` or `result`.
`go test -run TestMatches .` reproduces the panic. Restore `plan.go`
with `cp plan.orig plan.go`.

## Break the order

Swap two values in the assignment. Leave every directive intact.

<!-- # check audio-order exit=1 expect=audio-order -->
```sh
sed 's/"resample", "measure"/"measure", "resample"/' \
    plan.orig > plan.go
goproof .
```

Expect **exit 1**. Eleven goals still hold. The promise at `plan.go:43:1`
fails at `59:2`. Follow the branch decisions to the successful return.
The plan has `Second: "measure"` and `Third: "resample"` with `ok=true`.
The solver can choose a different profile from the two in the table.

<!-- # check replay-order exit=1 expect=order-test -->
```sh
go test -count=1 -run '^TestPlan$' .
```

`TestPlan` fails on both rows. Restore the original and check it again.

<!-- # check restore-audio exit=0 expect=audio -->
```sh
cp plan.orig plan.go
go test -count=1 .
goproof .
```

## Test the adapter separately

All 12 goals should be `Proven` again. They describe the returned
data and the predicate on the streams you supply. They cannot establish
that a process ran or that the stream metadata is accurate.

- Unit-test the adapter that builds the filter string. Check that it
  skips empty slots, uses the target layout and rate, measures before
  `apad` and passes 256 only for EAC3. Swapping filters in that adapter
  alone leaves the plan's contracts unchanged.
- In an integration test, run FFmpeg on a known input, inspect the
  actual output, and check errors, file writes and the debug log.
  Verify the sample count and that processing reached EOF. A matching
  stream header alone cannot rule out a truncated file.

For a different use of slices, [verify a group booking](examples.md#11-group-booking)
with an inductive proof of a fill loop. See the [CLI guide](cli.md#which-reports-can-be-compared)
before comparing reports that use named types or package constants.
