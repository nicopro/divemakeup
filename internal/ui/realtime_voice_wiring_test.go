package ui

import (
	"reflect"
	"strings"
	"testing"

	mygoui "github.com/egoist/mygo/ui"

	"github.com/web-casa/divemakeup/internal/config"
)

func TestDefaultProviderBuilderWiresRealtimeVoice(t *testing.T) {
	cases := []struct {
		name        string
		provider    config.ProviderID
		voice       string
		doubaoVoice string
		wantVoice   string
	}{
		{name: "gemini custom voice", provider: config.ProviderGemini, voice: "Aoede", wantVoice: "Aoede"},
		{name: "gemini trims whitespace", provider: config.ProviderGemini, voice: "  Kore  ", wantVoice: "Kore"},
		{name: "gemini ignores openai default alloy", provider: config.ProviderGemini, voice: config.DefaultTTSVoice, wantVoice: ""},
		{name: "gemini ignores padded alloy", provider: config.ProviderGemini, voice: "  alloy  ", wantVoice: ""},
		{name: "gemini whitespace only keeps default", provider: config.ProviderGemini, voice: "   ", wantVoice: ""},
		{name: "gemini empty keeps provider default", provider: config.ProviderGemini, voice: "", wantVoice: ""},
		{name: "openai keeps default alloy", provider: config.ProviderOpenAI, voice: config.DefaultTTSVoice, wantVoice: config.DefaultTTSVoice},
		{name: "openai custom voice", provider: config.ProviderOpenAI, voice: "shimmer", wantVoice: "shimmer"},
		{name: "openai whitespace only keeps default", provider: config.ProviderOpenAI, voice: "   ", wantVoice: ""},
		{name: "qwen custom voice", provider: config.ProviderQwen, voice: "Cherry", wantVoice: "Cherry"},
		{name: "qwen ignores openai default alloy", provider: config.ProviderQwen, voice: config.DefaultTTSVoice, wantVoice: ""},
		{name: "qwen whitespace only keeps default", provider: config.ProviderQwen, voice: "   ", wantVoice: ""},
		{name: "doubao honors provider doubao_voice", provider: config.ProviderDoubao, voice: config.DefaultTTSVoice, doubaoVoice: "zh_male_vv_jupiter_bigtts", wantVoice: "zh_male_vv_jupiter_bigtts"},
		{name: "doubao provider doubao_voice beats realtime_voice", provider: config.ProviderDoubao, voice: "Aoede", doubaoVoice: "zh_male_vv_jupiter_bigtts", wantVoice: "zh_male_vv_jupiter_bigtts"},
		{name: "doubao falls back to realtime_voice when doubao_voice is default", provider: config.ProviderDoubao, voice: "zh_male_custom", doubaoVoice: config.DefaultDoubaoVoice, wantVoice: "zh_male_custom"},
		{name: "doubao keeps default doubao_voice when realtime_voice is alloy", provider: config.ProviderDoubao, voice: config.DefaultTTSVoice, doubaoVoice: config.DefaultDoubaoVoice, wantVoice: config.DefaultDoubaoVoice},
		{name: "doubao empty doubao_voice and alloy yields empty for adapter default", provider: config.ProviderDoubao, voice: config.DefaultTTSVoice, doubaoVoice: "", wantVoice: ""},
	}

	secrets := config.NewMemorySecretStore()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := config.DefaultConfig()
			cfg.Provider.Active = tc.provider
			cfg.Speech.RealtimeVoice = tc.voice
			if tc.provider == config.ProviderDoubao {
				cfg.Provider.DoubaoVoice = tc.doubaoVoice
			}
			pol, err := config.BuildSessionPolicy(config.SessionPolicyInput{
				Config:          cfg,
				SessionID:       "sess-voice-test",
				Epoch:           1,
				PinnedDisplayID: "display-1",
			})
			if err != nil {
				t.Fatalf("BuildSessionPolicy(%s): %v", tc.provider, err)
			}
			prov, err := defaultProviderBuilderWithSTTOverrideAndConfig(pol, secrets, nil, "", "", "", nil)
			if err != nil {
				t.Fatalf("builder(%s): %v", tc.provider, err)
			}
			got := reflect.ValueOf(prov).Elem().FieldByName("opts").FieldByName("Voice").String()
			if got != tc.wantVoice {
				t.Fatalf("provider %s opts.Voice = %q, want %q", tc.provider, got, tc.wantVoice)
			}
		})
	}
}

func TestDefaultProviderBuilderInjectsSpeakingSpeedDirective(t *testing.T) {
	secrets := config.NewMemorySecretStore()

	cfgNormal := config.DefaultConfig()
	cfgNormal.Provider.Active = config.ProviderGemini
	cfgNormal.Speech.TTSSpeed = 1.0
	polNormal, err := config.BuildSessionPolicy(config.SessionPolicyInput{
		Config:          cfgNormal,
		SessionID:       "sess-speed-normal",
		Epoch:           1,
		PinnedDisplayID: "display-1",
	})
	if err != nil {
		t.Fatalf("BuildSessionPolicy normal: %v", err)
	}
	provNormal, err := defaultProviderBuilderWithSTTOverrideAndConfig(polNormal, secrets, nil, "", "", "", nil)
	if err != nil {
		t.Fatalf("builder normal: %v", err)
	}
	dirNormal := reflect.ValueOf(provNormal).Elem().FieldByName("opts").FieldByName("LanguageDirective").String()
	if strings.Contains(dirNormal, "Speaking pace:") {
		t.Fatalf("1.0x speed must not inject Speaking pace directive, got %q", dirNormal)
	}

	cfgFast := cfgNormal.Clone()
	cfgFast.Speech.TTSSpeed = 1.5
	polFast, err := config.BuildSessionPolicy(config.SessionPolicyInput{
		Config:          cfgFast,
		SessionID:       "sess-speed-fast",
		Epoch:           1,
		PinnedDisplayID: "display-1",
	})
	if err != nil {
		t.Fatalf("BuildSessionPolicy fast: %v", err)
	}
	provFast, err := defaultProviderBuilderWithSTTOverrideAndConfig(polFast, secrets, nil, "", "", "", nil)
	if err != nil {
		t.Fatalf("builder fast: %v", err)
	}
	dirFast := reflect.ValueOf(provFast).Elem().FieldByName("opts").FieldByName("LanguageDirective").String()
	if !strings.Contains(dirFast, "Speaking pace:") || !strings.Contains(dirFast, "1.5x") {
		t.Fatalf("1.5x speed must inject Speaking pace directive into LanguageDirective, got %q", dirFast)
	}
}

func TestSettingsV030VoiceAndSpeedRoundTrip(t *testing.T) {
	// Clean SettingsState preserves both DefaultConfig() (1.0) and legacy TTSSpeed == 0 without spurious dirty diffs.
	seed, err := NewSettingsState(mygoui.NewSignal(LangEN), config.DefaultConfig(), false, nil).BuildConfig()
	if err != nil {
		t.Fatalf("seed BuildConfig: %v", err)
	}
	for _, initSpeed := range []float64{1.0, 0} {
		cfgDef := seed.Clone()
		cfgDef.Provider.Active = config.ProviderGemini
		cfgDef.Speech.TTSSpeed = initSpeed
		st := NewSettingsState(mygoui.NewSignal(LangEN), cfgDef, false, nil)
		if st.hasUnsavedPrimaryDraftChanges() {
			cand, bErr := st.BuildConfig()
			t.Fatalf("clean SettingsState with TTSSpeed=%v reported unsaved changes (err=%v speechEqual=%v)", initSpeed, bErr, cand.Speech == cfgDef.Speech)
		}
		if got := st.V030.RealtimeVoice.Peek(); got != config.DefaultTTSVoice {
			t.Fatalf("clean DefaultConfig RealtimeVoice UI signal = %q, want %q", got, config.DefaultTTSVoice)
		}
		if got := st.V030.TTSSpeed.Peek(); got != initSpeed {
			t.Fatalf("TTSSpeed UI signal = %v, want %v", got, initSpeed)
		}
		roundTrip := cfgDef.Clone()
		st.V030.ApplyToConfig(&roundTrip)
		if roundTrip.Speech != cfgDef.Speech {
			t.Fatalf("clean ApplyToConfig (speed=%v) mutated Speech: got %+v, want %+v", initSpeed, roundTrip.Speech, cfgDef.Speech)
		}
	}

	// Editing signals persists cleanly into Config and syncs back symmetrically.
	cfgDef := config.DefaultConfig()
	cfgDef.Provider.Active = config.ProviderGemini
	sec := NewV030ModelSection(cfgDef)
	sec.RealtimeVoice.Set("Zephyr")
	sec.TTSSpeed.Set(1.5)
	out := cfgDef.Clone()
	sec.ApplyToConfig(&out)
	if out.Speech.RealtimeVoice != "Zephyr" {
		t.Fatalf("ApplyToConfig RealtimeVoice = %q, want Zephyr", out.Speech.RealtimeVoice)
	}
	if out.Speech.TTSSpeed != 1.5 {
		t.Fatalf("ApplyToConfig TTSSpeed = %v, want 1.5", out.Speech.TTSSpeed)
	}
	if err := out.Validate(); err != nil {
		t.Fatalf("Validate after ApplyToConfig: %v", err)
	}

	sec.SyncFromConfig(out)
	if got := sec.RealtimeVoice.Peek(); got != "Zephyr" {
		t.Fatalf("SyncFromConfig RealtimeVoice = %q, want Zephyr", got)
	}
	if got := sec.TTSSpeed.Peek(); got != 1.5 {
		t.Fatalf("SyncFromConfig TTSSpeed = %v, want 1.5", got)
	}
}
