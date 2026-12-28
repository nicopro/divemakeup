package config

import (
	"fmt"
	"math"
	"strconv"
)

// ResponseStyle is the Quick Settings "Response style" choice. It is not stored on its own:
// it is read from the turn style and verification depth that the choice writes.
type ResponseStyle string

const (
	ResponseStyleFast     ResponseStyle = "fast"
	ResponseStyleBalanced ResponseStyle = "balanced"
	ResponseStyleThorough ResponseStyle = "smart"
)

// ResponseStyleFor derives the style from the two config fields behind it.
func ResponseStyleFor(turn TurnStyle, verify VerifyMode) ResponseStyle {
	switch {
	case turn == TurnStyleConciseFast:
		return ResponseStyleFast
	case verify == VerifyModeOSThenVLM || verify == VerifyModeDualBrainBlind:
		return ResponseStyleThorough
	default:
		return ResponseStyleBalanced
	}
}

// Directive is the system-instruction text for the style. Balanced returns "" so the
// provider's default instructions stay as they are. The reply language is set separately.
func (s ResponseStyle) Directive() string {
	switch s {
	case ResponseStyleFast:
		return "Response style: quick. Answer in one or two short sentences. When pointing at something on screen, mark it right away and skip background explanation."
	case ResponseStyleThorough:
		return "Response style: thorough. Before you answer or mark anything, check the target against the current screen. Explain why, give the steps in order, and say what the user should see when it has worked."
	default:
		return ""
	}
}

// SpeakingSpeedDirective returns a system-instruction pace directive for non-default
// speaking speeds (configured via SpeechConfig.TTSSpeed). Default 1.0x (or unset <=0)
// returns "" so existing provider instructions stay unchanged.
func SpeakingSpeedDirective(speed float64) string {
	if speed <= 0 || math.IsNaN(speed) || math.IsInf(speed, 0) || math.Abs(speed-1.0) < 0.05 {
		return ""
	}
	label := strconv.FormatFloat(math.Round(speed*100)/100, 'f', -1, 64)
	switch {
	case speed < 1.0:
		return fmt.Sprintf("Speaking pace: slow and clear (~%sx normal speed) with unhurried cadence and brief pauses between phrases.", label)
	case speed >= 1.4:
		return fmt.Sprintf("Speaking pace: brisk and fast (~%sx normal speed) with tight cadence and minimal pauses between phrases, keeping pronunciation crisp.", label)
	default:
		return fmt.Sprintf("Speaking pace: moderately fast (~%sx normal speed) with crisp cadence and minimal filler pauses.", label)
	}
}
