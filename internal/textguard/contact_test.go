package textguard

import "testing"

func TestNormalise(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{name: "full-width digits", in: "０７７００９００１２３", want: "07700900123"},
		{name: "non-breaking space", in: "07700\u00A0900123", want: "07700 900123"},
		{name: "zero width", in: "07\u200B700\u200C9\u200D00123\uFEFF", want: "07700900123"},
		{name: "variation selector", in: "07700\uFE0F900123", want: "07700900123"},
		{name: "combining grapheme joiner", in: "07700\u034F900123", want: "07700900123"},
		{name: "arabic indic", in: "٠٧٧٠٠٩٠٠١٢٣", want: "07700900123"},
		{name: "eastern arabic indic", in: "۰۷۷۰۰۹۰۰۱۲۳", want: "07700900123"},
		{name: "devanagari", in: "०७७००९००१२३", want: "07700900123"},
		{name: "bengali", in: "০৭৭০০৯০০১২৩", want: "07700900123"},
		{name: "thai", in: "๐๗๗๐๐๙๐๐๑๒๓", want: "07700900123"},
		{name: "unicode dash and dot", in: "a\u2010b\u2024c\u3002d", want: "a-b.c.d"},
		{name: "collapse whitespace", in: "  a\t\tb\n c  ", want: "a b c"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := Normalise(test.in); got != test.want {
				t.Fatalf("Normalise(%q) = %q, want %q", test.in, got, test.want)
			}
		})
	}
}

func TestCheckReasons(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want ContactReason
	}{
		{name: "phone", in: "Call +44 7700 900123", want: ReasonPhone},
		{name: "phone comma", in: "Call 07700,900123", want: ReasonPhone},
		{name: "phone underscore", in: "Call 07700_900123", want: ReasonPhone},
		{name: "phone letter O", in: "Call 07700 9OO123", want: ReasonPhone},
		{name: "email", in: "me@example.com", want: ReasonEmail},
		{name: "url", in: "see https://example.com/player", want: ReasonURL},
		{name: "domain", in: "example.com/player", want: ReasonDomain},
		{name: "instagram", in: "instagram.com/player", want: ReasonSocial},
		{name: "handle", in: "DM @player", want: ReasonSocial},
		{name: "at dot wording", in: "alex at example dot com", want: ReasonEmail},
		{name: "parenthesised at dot", in: "alex(at)example(dot)com", want: ReasonEmail},
		{name: "bracketed at dot", in: "alex [at] example [dot] com", want: ReasonEmail},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, found := Check(test.in)
			if !found || got != test.want {
				t.Fatalf("Check(%q) = %q, %v; want %q, true", test.in, got, found, test.want)
			}
			if !ContainsContactDetails(test.in) {
				t.Fatalf("ContainsContactDetails(%q) = false, want true", test.in)
			}
		})
	}
}

func TestCheckAllowsOrdinaryText(t *testing.T) {
	for _, text := range []string{
		"I play at Kensington Tennis Club",
		"29 October 2026, courts 3-4",
		"Tuesday evening rallies",
		"José",
	} {
		if reason, found := Check(text); found {
			t.Fatalf("Check(%q) = %q, true; want no match", text, reason)
		}
	}
}

func TestCheckBlocksObfuscatedForms(t *testing.T) {
	for _, text := range []string{
		"07700\u00A0900123",
		"０７７００９００１２３",
		"07\u200B700\u200B900123",
		"07700\uFE0F900123",
		"07700\u034F900123",
		"٠٧٧٠٠٩٠٠١٢٣",
		"०७७००९००१२३",
		"০৭৭০০৯০০১২৩",
		"๐๗๗๐๐๙๐๐๑๒๓",
	} {
		if reason, found := Check(text); !found || reason != ReasonPhone {
			t.Fatalf("Check(%q) = %q, %v; want phone, true", text, reason, found)
		}
	}
}

func TestCheckColonAndKeycapPhoneSeparators(t *testing.T) {
	tests := []struct {
		name string
		text string
	}{
		{name: "colon separated phone", text: "call 07700:900123"},
		{name: "keycap digits", text: "call 0\ufe0f\u20e37\ufe0f\u20e37\ufe0f\u20e30\ufe0f\u20e30\ufe0f\u20e39\ufe0f\u20e30\ufe0f\u20e30\ufe0f\u20e31\ufe0f\u20e32\ufe0f\u20e33\ufe0f\u20e3 now"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			reason, found := Check(test.text)
			if !found || reason != ReasonPhone {
				t.Fatalf("Check(%q) = %v, %v; want phone, true", test.text, reason, found)
			}
		})
	}
	for _, legit := range []string{"meet at 12:30 on court 3", "I play tennis on Tuesdays"} {
		if _, found := Check(legit); found {
			t.Fatalf("Check(%q) flagged legitimate text", legit)
		}
	}
}

func TestCheckDigitScriptsAndUnderscoreForms(t *testing.T) {
	blocked := []string{
		// Sinhala digits (U+0DE6 block) spelling 07700900123.
		"\u0de6\u0ded\u0ded\u0de6\u0de6\u0def\u0de6\u0de6\u0de7\u0de8\u0de9",
		// Adlam digits (U+1E950 block) spelling 07700900123.
		"\U0001e950\U0001e957\U0001e957\U0001e950\U0001e950\U0001e959\U0001e950\U0001e950\U0001e951\U0001e952\U0001e953",
		"alex_at_example.com",
		"alex {at} example {dot} com",
		"alex_at example dot com",
	}
	for _, in := range blocked {
		if reason, found := Check(in); !found {
			t.Errorf("Check(%q) allowed, want blocked", in)
		} else if reason == "" {
			t.Errorf("Check(%q) blocked with empty reason", in)
		}
	}
	allowed := []string{"hello_world", "meet at 5", "look_at_this later"}
	for _, in := range allowed {
		if _, found := Check(in); found {
			t.Errorf("Check(%q) blocked, want allowed", in)
		}
	}
}
