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

//proof:requires codec == Opus || codec == EAC3
//proof:ensures codec != EAC3 || (op == "apad" && samples == 256)
//proof:ensures codec != Opus || (op == "" && samples == 0)
func padding(codec Codec) (op string, samples int) {
	if codec == EAC3 {
		return "apad", 256
	}
	return "", 0
}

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
