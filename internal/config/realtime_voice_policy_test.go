package config

import (
	"math"
	"strings"
	"testing"
)

func TestSessionPolicyVoiceBoundaryAndPlatformSwitchReset(t *testing.T) {
	// 1. Changing Speech.RealtimeVoice triggers RequiresReauthorization and changes PolicyHash.
	cfg1 := DefaultConfig()
	cfg1.Provider.Active = ProviderGemini
	cfg1.Speech.RealtimeVoice = "Puck"
	p1, err := BuildSessionPolicy(SessionPolicyInput{Config: cfg1, SessionID: "s1", Epoch: 1, PinnedDisplayID: "d1"})
	if err != nil {
		t.Fatalf("BuildSessionPolicy p1: %v", err)
	}
	cfg2 := cfg1.Clone()
	cfg2.Speech.RealtimeVoice = "Aoede"
	p2, err := BuildSessionPolicy(SessionPolicyInput{Config: cfg2, SessionID: "s1", Epoch: 1, PinnedDisplayID: "d1"})
	if err != nil {
		t.Fatalf("BuildSessionPolicy p2: %v", err)
	}
	if need, _ := p1.RequiresReauthorization(p2); !need {
		t.Fatal("changing Speech.RealtimeVoice must require reauthorization")
	}
	if p1.PolicyHash() == p2.PolicyHash() {
		t.Fatal("changing Speech.RealtimeVoice must update PolicyHash")
	}

	// 2. Freezing Provider.DoubaoVoice triggers RequiresReauthorization and changes PolicyHash.
	dCfg1 := DefaultConfig()
	dCfg1.Provider.Active = ProviderDoubao
	dCfg1.Provider.DoubaoVoice = DefaultDoubaoVoice
	dp1, err := BuildSessionPolicy(SessionPolicyInput{Config: dCfg1, SessionID: "s2", Epoch: 1, PinnedDisplayID: "d1"})
	if err != nil {
		t.Fatalf("BuildSessionPolicy dp1: %v", err)
	}
	dCfg2 := dCfg1.Clone()
	dCfg2.Provider.DoubaoVoice = "zh_male_vv_jupiter_bigtts"
	dp2, err := BuildSessionPolicy(SessionPolicyInput{Config: dCfg2, SessionID: "s2", Epoch: 1, PinnedDisplayID: "d1"})
	if err != nil {
		t.Fatalf("BuildSessionPolicy dp2: %v", err)
	}
	if dp2.DoubaoVoice() != "zh_male_vv_jupiter_bigtts" {
		t.Fatalf("DoubaoVoice() = %q, want zh_male_vv_jupiter_bigtts", dp2.DoubaoVoice())
	}
	if need, _ := dp1.RequiresReauthorization(dp2); !need {
		t.Fatal("changing Provider.DoubaoVoice must require reauthorization")
	}
	if dp1.PolicyHash() == dp2.PolicyHash() {
		t.Fatal("changing Provider.DoubaoVoice must update PolicyHash")
	}

	// 3. buildPlatformConfigPatch preserves RealtimeVoice on same provider and resets stale voice on provider switch.
	sameGemini, _, _, err := buildPlatformConfigPatch(cfg2, PlatformGemini, "", "", "", "gemini-3.8-live")
	if err != nil {
		t.Fatalf("buildPlatformConfigPatch same Gemini: %v", err)
	}
	if sameGemini.Speech.RealtimeVoice != "Aoede" {
		t.Fatalf("same-provider preset should preserve RealtimeVoice, got %q", sameGemini.Speech.RealtimeVoice)
	}
	switchedQwen, _, _, err := buildPlatformConfigPatch(cfg2, PlatformBailian, "cn", "", "", "")
	if err != nil {
		t.Fatalf("buildPlatformConfigPatch Gemini->Bailian: %v", err)
	}
	if switchedQwen.Speech.RealtimeVoice != "" {
		t.Fatalf("cross-provider preset Gemini->Bailian must clear stale RealtimeVoice, got %q", switchedQwen.Speech.RealtimeVoice)
	}
	switchedOpenAI, _, _, err := buildPlatformConfigPatch(cfg2, PlatformOpenAI, "", "", "", "")
	if err != nil {
		t.Fatalf("buildPlatformConfigPatch Gemini->OpenAI: %v", err)
	}
	if switchedOpenAI.Speech.RealtimeVoice != DefaultTTSVoice {
		t.Fatalf("cross-provider preset Gemini->OpenAI must reset RealtimeVoice to %q, got %q", DefaultTTSVoice, switchedOpenAI.Speech.RealtimeVoice)
	}
	switchedDoubao, _, _, err := buildPlatformConfigPatch(cfg2, PlatformDoubao, "", "", "", "")
	if err != nil {
		t.Fatalf("buildPlatformConfigPatch Gemini->Doubao: %v", err)
	}
	if switchedDoubao.Speech.RealtimeVoice != "" {
		t.Fatalf("cross-provider preset Gemini->Doubao must clear stale RealtimeVoice, got %q", switchedDoubao.Speech.RealtimeVoice)
	}
}

func TestSpeakingSpeedDirectiveAndPolicyHash(t *testing.T) {
	for _, neutral := range []float64{0, -1, 1.0, 1.02, 0.98, math.NaN(), math.Inf(1)} {
		if got := SpeakingSpeedDirective(neutral); got != "" {
			t.Fatalf("SpeakingSpeedDirective(%v) = %q, want empty", neutral, got)
		}
	}
	if got := SpeakingSpeedDirective(0.85); !strings.Contains(got, "slow") || !strings.Contains(got, "0.85x") {
		t.Fatalf("SpeakingSpeedDirective(0.85) = %q", got)
	}
	if got := SpeakingSpeedDirective(1.25); !strings.Contains(got, "1.25x") {
		t.Fatalf("SpeakingSpeedDirective(1.25) = %q", got)
	}
	if got := SpeakingSpeedDirective(1.5); !strings.Contains(got, "brisk") || !strings.Contains(got, "1.5x") {
		t.Fatalf("SpeakingSpeedDirective(1.5) = %q", got)
	}

	cfg1 := DefaultConfig()
	cfg1.Provider.Active = ProviderGemini
	cfg1.Speech.TTSSpeed = 1.0
	p1, err := BuildSessionPolicy(SessionPolicyInput{Config: cfg1, SessionID: "sp1", Epoch: 1, PinnedDisplayID: "d1"})
	if err != nil {
		t.Fatalf("BuildSessionPolicy p1: %v", err)
	}
	cfg2 := cfg1.Clone()
	cfg2.Speech.TTSSpeed = 1.5
	p2, err := BuildSessionPolicy(SessionPolicyInput{Config: cfg2, SessionID: "sp1", Epoch: 1, PinnedDisplayID: "d1"})
	if err != nil {
		t.Fatalf("BuildSessionPolicy p2: %v", err)
	}
	if need, _ := p1.RequiresReauthorization(p2); !need {
		t.Fatal("changing Speech.TTSSpeed must require reauthorization")
	}
	if p1.PolicyHash() == p2.PolicyHash() {
		t.Fatal("changing Speech.TTSSpeed must update PolicyHash")
	}
}
