package i18n

import (
	"errors"
	"testing"

	"rsagent/internal/msg"
)

func TestSayFollowsTheLanguage(t *testing.T) {
	defer SetLang(Current())
	err := msg.SerialNotOpen().With(errors.New("raw detail"))
	SetLang(EN)
	en := Say(err)
	SetLang(TW)
	if tw := Say(err); en == tw || en != "The serial port is not open: raw detail" {
		t.Fatalf("%q / %q", en, tw)
	}
	if Say(nil) != "" || Say(errors.New("raw")) != "raw" {
		t.Fatal("errors without a code must be shown as they are")
	}
}

func TestNormalize(t *testing.T) {
	for in, want := range map[string]Lang{"zh-Hant-TW": TW, "zh_CN.UTF-8": TW, "zh-Hans": TW, "en-US": EN, "en": EN, "fr": "", "": ""} {
		if got := Normalize(in); got != want {
			t.Errorf("Normalize(%q) = %q, want %q", in, got, want)
		}
	}
}
