package ui

import (
	"reflect"
	"testing"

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
