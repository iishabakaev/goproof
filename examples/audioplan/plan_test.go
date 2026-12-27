package audioplan

import "testing"

func TestPlan(t *testing.T) {
	src := Stream{Rate: 44100, Channels: 2, ChannelLayout: "LR"}
	p := Profile{1, 48000, 2, EAC3, "LR", "RL"}
	want := AudioPlan{Stream{EAC3, 48000, 2, "RL"}, "remap", "resample", "measure", "apad", 256}
	if got, ok := BuildPlan(p, src); !ok || got != want {
		t.Errorf("EAC3 plan = %+v, %t, want %+v, true", got, ok, want)
	} else if !Matches([]Stream{want.Output}, got.Output) || Matches([]Stream{src}, got.Output) {
		t.Error("failed to distinguish the planned output stream from the source")
	}
	p.Codec, p.Layout = Opus, "LR"
	want = AudioPlan{Stream{Opus, 48000, 2, "LR"}, "", "resample", "measure", "", 0}
	if got, ok := BuildPlan(p, src); !ok || got != want {
		t.Errorf("Opus plan = %+v, %t, want %+v, true", got, ok, want)
	}
}

func TestReject(t *testing.T) {
	p := Profile{1, 48000, 2, EAC3, "LR", "RL"}
	if got, ok := BuildPlan(p, Stream{Channels: 1, ChannelLayout: "LR"}); ok || got != (AudioPlan{}) {
		t.Errorf("channel mismatch: got %+v, %t", got, ok)
	}
	for _, p := range []Profile{
		{1, 48000, -1, Opus, "LR", "LR"},
		{1, 48000, 0, EAC3, "LR", "LR"},
		{1, 48000, 2, EAC3, "RL", "LR"},
		{1, 48000, 2, "other", "LR", "LR"},
		{2, 48000, 2, Opus, "LR", "LR"},
		{1, 44100, 2, Opus, "LR", "LR"},
	} {
		src := Stream{Channels: p.Channels, ChannelLayout: "LR"}
		if got, ok := BuildPlan(p, src); ok || got != (AudioPlan{}) {
			t.Errorf("accepted or retained data for %+v: %+v, %t", p, got, ok)
		}
	}
}

func TestMatches(t *testing.T) {
	want := Stream{EAC3, 48000, 2, "RL"}
	if !Matches([]Stream{want}, want) {
		t.Fatal("rejected the expected stream")
	}
	for _, out := range [][]Stream{
		nil, {}, {want, want},
		{{Opus, 48000, 2, "RL"}},
		{{EAC3, 44100, 2, "RL"}},
		{{EAC3, 48000, 1, "RL"}},
		{{EAC3, 48000, 2, "LR"}},
	} {
		if Matches(out, want) {
			t.Errorf("accepted %+v", out)
		}
	}
}
