package profile

import (
	"fmt"
	"strings"
	"testing"
)

func validProfileInput() profileInput {
	return profileInput{
		AvatarID:         "portrait-01",
		Racquets:         []racquetSelection{},
		DisplayName:      "Alex",
		Gender:           "woman",
		SkillLevel:       "intermediate",
		Bio:              "Tuesday evening rallies.",
		GenderPreference: "all",
		MinAge:           25,
		MaxAge:           45,
		SkillTolerance:   1,
		Availability: []availabilityInput{
			{Weekday: 2, Start: "18:00", End: "21:00"},
		},
	}
}

func TestValidateProfileAcceptsValidInput(t *testing.T) {
	input := validProfileInput()
	input.DisplayName = "Alex"
	input.Ranking = stringPointer(" 10.5 ")
	got, err := validateProfile(input)
	if err != nil {
		t.Fatalf("validateProfile() returned error: %v", err)
	}
	if got.DisplayName != "Alex" || got.Ranking == nil || *got.Ranking != "10.5" {
		t.Fatalf("profile was not normalized: %#v", got)
	}
}

func TestValidateProfileRejectsInvalidFields(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*profileInput)
	}{
		{name: "empty avatar", mutate: func(p *profileInput) { p.AvatarID = "" }},
		{name: "too many racquets", mutate: func(p *profileInput) {
			p.Racquets = []racquetSelection{{RacquetID: "a"}, {RacquetID: "b"}, {RacquetID: "c"}, {RacquetID: "d"}}
		}},
		{name: "duplicate racquet", mutate: func(p *profileInput) {
			p.Racquets = []racquetSelection{{RacquetID: "a"}, {RacquetID: "a"}}
		}},
		{name: "multiple preferred", mutate: func(p *profileInput) {
			p.Racquets = []racquetSelection{{RacquetID: "a", Preferred: true}, {RacquetID: "b", Preferred: true}}
		}},
		{name: "empty name", mutate: func(p *profileInput) { p.DisplayName = " " }},
		{name: "long name", mutate: func(p *profileInput) { p.DisplayName = strings.Repeat("a", 51) }},
		{name: "name newline", mutate: func(p *profileInput) { p.DisplayName = "Alex\nSmith" }},
		{name: "gender", mutate: func(p *profileInput) { p.Gender = "other" }},
		{name: "skill", mutate: func(p *profileInput) { p.SkillLevel = "expert" }},
		{name: "long bio", mutate: func(p *profileInput) { p.Bio = strings.Repeat("🎾", 201) }},
		{name: "long ranking", mutate: func(p *profileInput) { p.Ranking = stringPointer(strings.Repeat("1", 51)) }},
		{name: "NUL bio", mutate: func(p *profileInput) { p.Bio = "bad\x00text" }},
		{name: "gender preference", mutate: func(p *profileInput) { p.GenderPreference = "women only" }},
		{name: "minimum age too low", mutate: func(p *profileInput) { p.MinAge = 17 }},
		{name: "maximum age too high", mutate: func(p *profileInput) { p.MaxAge = 121 }},
		{name: "reversed ages", mutate: func(p *profileInput) { p.MinAge, p.MaxAge = 50, 40 }},
		{name: "skill tolerance", mutate: func(p *profileInput) { p.SkillTolerance = 2 }},
		{name: "weekday too low", mutate: func(p *profileInput) { p.Availability[0].Weekday = 0 }},
		{name: "weekday too high", mutate: func(p *profileInput) { p.Availability[0].Weekday = 8 }},
		{name: "overnight", mutate: func(p *profileInput) { p.Availability[0].Start, p.Availability[0].End = "22:00", "02:00" }},
		{name: "equal times", mutate: func(p *profileInput) { p.Availability[0].Start, p.Availability[0].End = "18:00", "18:00" }},
		{name: "invalid time", mutate: func(p *profileInput) { p.Availability[0].Start = "25:00" }},
		{name: "no availability", mutate: func(p *profileInput) { p.Availability = nil }},
		{name: "duplicate slots", mutate: func(p *profileInput) { p.Availability = append(p.Availability, p.Availability[0]) }},
		{name: "too many slots", mutate: func(p *profileInput) {
			p.Availability = nil
			for i := 0; i < 21; i++ {
				p.Availability = append(p.Availability, availabilityInput{Weekday: 1, Start: fmt.Sprintf("%02d:00", i), End: fmt.Sprintf("%02d:00", i+1)})
			}
		}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			input := validProfileInput()
			test.mutate(&input)
			if _, err := validateProfile(input); err == nil {
				t.Fatal("validateProfile() accepted invalid input")
			}
		})
	}
}

func TestValidateProfileBlocksContactDetails(t *testing.T) {
	for _, text := range []string{
		"player@example.com",
		"https://example.com/player",
		"www.example.com/player",
		"instagram.com/player",
		"t.me/player",
		"discord.gg/player",
		"example.com/player",
		"example.dev",
		"DM @player",
		"DM:@player",
		"Call +44 7700 900123",
		"Call 07700 900123",
		"Call 1234 5678",
		"Call 123 456 789",
		"Call 29-10-2026",
		"Call 2026-10-29",
		"Reach me on 29-10-2026",
		"Reach me from 2026-10-29",
	} {
		t.Run(text, func(t *testing.T) {
			input := validProfileInput()
			input.Bio = text
			if _, err := validateProfile(input); err == nil {
				t.Fatalf("validateProfile() allowed contact details %q", text)
			}
			input = validProfileInput()
			input.DisplayName = text
			if _, err := validateProfile(input); err == nil {
				t.Fatalf("validateProfile() allowed name contact details %q", text)
			}
		})
	}
}

func TestValidateProfileAllowsNonContactText(t *testing.T) {
	input := validProfileInput()
	input.Bio = "I play Monday 18:00-21:00. My ranking is 10.5."
	if _, err := validateProfile(input); err != nil {
		t.Fatalf("validateProfile() rejected ordinary text: %v", err)
	}
}

func TestValidateProfileRejectsAmbiguousDateShapedNumbers(t *testing.T) {
	for _, text := range []string{
		"Available 2026-10-29",
		"Played 2026.10.29",
		"Available 29-10-2026",
		"Played 29/10/2026",
		"Played 2026.10.29. Phone died after match",
	} {
		t.Run(text, func(t *testing.T) {
			input := validProfileInput()
			input.Bio = text
			if _, err := validateProfile(input); err == nil {
				t.Fatalf("validateProfile() allowed ambiguous date/phone sequence %q", text)
			}
		})
	}
}

func TestValidateProfileAllowsUnicodeBioAtLimit(t *testing.T) {
	input := validProfileInput()
	input.Bio = strings.Repeat("🎾", 200)
	if _, err := validateProfile(input); err != nil {
		t.Fatalf("validateProfile() rejected 200 characters: %v", err)
	}
}

func stringPointer(value string) *string {
	return &value
}

func TestValidateProfileNormalizesInstagramHandle(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  string
	}{
		{name: "strips leading at", input: "@Priya.Plays", want: "priya.plays"},
		{name: "trims spaces", input: "  priya_plays  ", want: "priya_plays"},
		{name: "allows digits and dots", input: "player.2026", want: "player.2026"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			input := validProfileInput()
			handle := test.input
			input.InstagramHandle = &handle
			got, err := validateProfile(input)
			if err != nil {
				t.Fatalf("validateProfile() error: %v", err)
			}
			if got.InstagramHandle == nil || *got.InstagramHandle != test.want {
				t.Fatalf("handle = %v, want %q", got.InstagramHandle, test.want)
			}
		})
	}
}

func TestValidateProfileClearsEmptyInstagramHandle(t *testing.T) {
	input := validProfileInput()
	handle := "   "
	input.InstagramHandle = &handle
	got, err := validateProfile(input)
	if err != nil {
		t.Fatalf("validateProfile() error: %v", err)
	}
	if got.InstagramHandle != nil {
		t.Fatalf("handle = %q, want nil", *got.InstagramHandle)
	}
}

func TestValidateProfileRejectsInvalidInstagramHandle(t *testing.T) {
	for _, handle := range []string{
		"priya plays",
		"priya-plays",
		"priya/plays",
		strings.Repeat("a", 31),
		".priya",
		"priya.",
		"priya..plays",
		"priya@plays",
	} {
		t.Run(handle, func(t *testing.T) {
			input := validProfileInput()
			value := handle
			input.InstagramHandle = &value
			if _, err := validateProfile(input); err == nil {
				t.Fatalf("validateProfile() accepted handle %q", handle)
			}
		})
	}
}

func TestValidateProfileDisplayNameGrammar(t *testing.T) {
	accepted := []string{"Alex", "A", "José", "O'Brien", "Anne-Marie", "Mary Jane"}
	for _, name := range accepted {
		t.Run("accept "+name, func(t *testing.T) {
			input := validProfileInput()
			input.DisplayName = name
			if _, err := validateProfile(input); err != nil {
				t.Fatalf("validateProfile() rejected %q: %v", name, err)
			}
		})
	}
	rejected := []string{"", " ", "Mary  Jane", " Mary", "Mary ", "Mary1", "A-", "-A", "🎾", "Mary\nJane", "Mary.Smith", "\u3164", "\u115F", "\uFFA0", "Alex\u3164"}
	for _, name := range rejected {
		t.Run("reject "+name, func(t *testing.T) {
			input := validProfileInput()
			input.DisplayName = name
			if _, err := validateProfile(input); err == nil {
				t.Fatalf("validateProfile() accepted %q", name)
			}
		})
	}
}

func TestValidateProfileRejectsObfuscatedContact(t *testing.T) {
	tests := []struct {
		text string
		want string
	}{
		{text: "Call 07700\u00A0900123", want: "bio: contact details are not allowed"},
		{text: "Call ０７７００９００１２３", want: "bio: contact details are not allowed"},
		{text: "Call 07\u200B700\u200B900123", want: "bio: contact details are not allowed"},
		{text: "Mail alex at example dot com", want: "bio: contact details are not allowed"},
		{text: "DM @player", want: "bio: contact details are not allowed"},
		{text: "See instagram.com/player", want: "bio: contact details are not allowed"},
		{text: "See example.com/player", want: "bio: links are not allowed; name the club instead"},
	}
	for _, test := range tests {
		t.Run(test.text, func(t *testing.T) {
			input := validProfileInput()
			input.Bio = test.text
			_, err := validateProfile(input)
			if err == nil || err.Error() != test.want {
				t.Fatalf("validateProfile() error = %v, want %q", err, test.want)
			}
			if strings.Contains(err.Error(), "example.com") || strings.Contains(err.Error(), "07700") {
				t.Fatalf("error echoed contact detail: %v", err)
			}
		})
	}
}

func TestValidateProfilePlayStyleEnums(t *testing.T) {
	input := validProfileInput()
	input.Competitiveness = stringPointer("competitive")
	input.Format = stringPointer("doubles")
	got, err := validateProfile(input)
	if err != nil {
		t.Fatalf("validateProfile() returned error: %v", err)
	}
	if got.Competitiveness == nil || *got.Competitiveness != "competitive" ||
		got.Format == nil || *got.Format != "doubles" {
		t.Fatalf("play style not preserved: %#v", got)
	}

	invalidCompetitive := validProfileInput()
	invalidCompetitive.Competitiveness = stringPointer("pro")
	if _, err := validateProfile(invalidCompetitive); err == nil {
		t.Fatal("validateProfile() accepted invalid competitiveness")
	}
	invalidFormat := validProfileInput()
	invalidFormat.Format = stringPointer("triples")
	if _, err := validateProfile(invalidFormat); err == nil {
		t.Fatal("validateProfile() accepted invalid format")
	}

	empty := validProfileInput()
	empty.Competitiveness = stringPointer("  ")
	empty.Format = stringPointer("")
	got, err = validateProfile(empty)
	if err != nil {
		t.Fatalf("validateProfile() empty play style error: %v", err)
	}
	if got.Competitiveness != nil || got.Format != nil {
		t.Fatalf("empty play style not cleared: %#v", got)
	}
}
