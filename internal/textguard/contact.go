package textguard

import (
	"regexp"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

// ContactReason identifies which contact rule matched. The matched text is
// never returned to callers, so it cannot leak into responses or logs.
type ContactReason string

const (
	ReasonPhone  ContactReason = "phone"
	ReasonEmail  ContactReason = "email"
	ReasonURL    ContactReason = "url"
	ReasonDomain ContactReason = "domain"
	ReasonSocial ContactReason = "social"
)

var (
	contactURL    = regexp.MustCompile(`(?i)(?:https?://|www\.)\S+`)
	contactDomain = regexp.MustCompile(`(?i)\b(?:[a-z0-9](?:[a-z0-9-]*[a-z0-9])?\.)+[a-z]{2,63}(?::\d+)?(?:/\S*)?`)
	contactEmail  = regexp.MustCompile(`[A-Za-z0-9._%+\-]+@[A-Za-z0-9.\-]+\.[A-Za-z]{2,}`)
	contactSocial = regexp.MustCompile(`(?i)(?:instagram\.com|instagr\.am)/\S*|(?:^|[^A-Za-z0-9_])@[A-Za-z0-9_.-]+`)
	contactPhone  = regexp.MustCompile(`\+?\d[\d\s()./,;_-]{6,}\d`)

	// contactPhoneLetters catches numbers where O/o stand in for zero.
	contactPhoneLetters = regexp.MustCompile(`\+?[0-9Oo][0-9Oo\s()./,;_-]{6,}[0-9Oo]`)

	atDotPhrase = regexp.MustCompile(`(?i)\b[A-Za-z0-9._%+\-]+\s+at\s+[A-Za-z0-9\-]+(?:\s+dot\s+[A-Za-z0-9\-]+)+\b`)
	atWord      = regexp.MustCompile(`(?i)\s+at\s+`)
	dotWord     = regexp.MustCompile(`(?i)\s+dot\s+`)
	parenAt     = regexp.MustCompile(`(?i)\s*[\(\[\{]\s*at\s*[\)\]\}]\s*`)
	parenDot    = regexp.MustCompile(`(?i)\s*[\(\[\{]\s*dot\s*[\)\]\}]\s*`)
	underAt     = regexp.MustCompile(`(?i)(?:_at_|\s+at_|_at\s)`)
	underDot    = regexp.MustCompile(`(?i)(?:_dot_|\s+dot_|_dot\s)`)
	// "alex@ example dot com" (after underscore folding): dot-words
	// following an already-folded @ still form a domain.
	atDotAfterAt = regexp.MustCompile(`(?i)\b[A-Za-z0-9._%+\-]+@[A-Za-z0-9\-]+(?:\s+dot\s+[A-Za-z0-9\-]+)+\b`)
	colonRun     = regexp.MustCompile(`\d[\d:]*\d`)
	clockRange   = regexp.MustCompile(`^([01]?\d|2[0-3]):[0-5]\d(?:-([01]?\d|2[0-3]):[0-5]\d)?$`)
)

var digitBlocks = []rune{
	'\u0660', '\u06F0', '\u07C0', // Arabic-Indic, Eastern Arabic, Nko
	'\u0966', '\u09E6', '\u0A66', '\u0AE6', '\u0B66', '\u0BE6', // Indic
	'\u0C66', '\u0CE6', '\u0D66', '\u0DE6', '\u0E50', '\u0ED0', '\u0F20',
	'\u1040', '\u1090', '\u17E0', '\u1810', '\u1946', '\u19D0',
	'\u1B50', '\u1BB0', '\u1C40', '\u1C50', '\uA620', '\uA8D0',
	'\uA900', '\uA9D0', '\uAA50', '\uABF0',
	'\U000104A0', '\U00010D30', '\U00011066', '\U000110F0', '\U00011136',
	'\U000111D0', '\U000112F0', '\U00011450', '\U000114D0', '\U00011650',
	'\U000116C0', '\U00011730', '\U000118E0', '\U00011950', '\U00011C50',
	'\U00011D50', '\U00011DA0', '\U00011F50', '\U00016A60', '\U00016AC0',
	'\U00016B50', '\U0001D7CE', '\U0001E140', '\U0001E2F0', '\U0001E950',
	'\U0001FBF0',
}

// foldDigit maps a decimal digit from a supported script to ASCII. NFKC
// already handles full-width forms; the blocks cover the rest.
func foldDigit(r rune) (rune, bool) {
	for _, base := range digitBlocks {
		if r >= base && r <= base+9 {
			return '0' + (r - base), true
		}
	}
	return r, false
}

// Normalise maps common look-alike characters to their plain ASCII form and
// removes invisible characters. It is used only for matching; stored text is
// never rewritten.
func Normalise(text string) string {
	var builder strings.Builder
	builder.Grow(len(text))
	for _, r := range norm.NFKC.String(text) {
		if unicode.Is(unicode.Cf, r) {
			continue
		}
		// Combining enclosing marks (keycap U+20E3) and variation selectors
		// otherwise split digit runs past the phone check (#68).
		if unicode.Is(unicode.Mn, r) || unicode.Is(unicode.Me, r) {
			continue
		}
		switch r {
		case '\u200B', '\u200C', '\u200D', '\uFEFF', '\u034F', '\uFE0E', '\uFE0F', '\u2060', '\u00AD', '\u180E':
			continue
		case '\u2010', '\u2011', '\u2012', '\u2013', '\u2014', '\u2015', '\u2212':
			r = '-'
		case '\u2024', '\uFF0E', '\u3002':
			r = '.'
		}
		if folded, ok := foldDigit(r); ok {
			r = folded
		}
		builder.WriteRune(r)
	}
	joined := strings.Join(strings.Fields(builder.String()), " ")
	return foldDigitColonSeparators(joined)
}

// foldDigitColonSeparators rewrites digit runs joined by ':' (e.g.
// 07700:900123) to space-separated form so the phone pattern sees them,
// while leaving clock times (HH:MM, optionally ranges) untouched: a
// colon group only folds when the full joined digit count reaches 8 and
// the group is not a plausible time (hour<24, minute<60 single colon).
func foldDigitColonSeparators(text string) string {
	return colonRun.ReplaceAllStringFunc(text, func(group string) string {
		digits := 0
		for _, r := range group {
			if r >= '0' && r <= '9' {
				digits++
			}
		}
		if digits < 8 {
			return group
		}
		// Plausible clock time or time range: leave alone.
		if clockRange.MatchString(group) {
			return group
		}
		return strings.ReplaceAll(group, ":", " ")
	})
}

// Check returns the first contact rule that matches, after normalisation.
func Check(text string) (ContactReason, bool) {
	normalised := foldAtDot(Normalise(text))
	switch {
	case contactURL.MatchString(normalised):
		return ReasonURL, true
	case contactEmail.MatchString(normalised):
		return ReasonEmail, true
	case contactSocial.MatchString(normalised):
		return ReasonSocial, true
	case ContainsPhoneNumber(normalised):
		return ReasonPhone, true
	case contactDomain.MatchString(normalised):
		return ReasonDomain, true
	}
	return "", false
}

// ContainsContactDetails keeps the boolean API used by moderation.
func ContainsContactDetails(text string) bool {
	_, found := Check(text)
	return found
}

// ContainsPhoneNumber reports an 8+ digit candidate. Callers must pass
// normalised text; Check does this automatically.
func ContainsPhoneNumber(text string) bool {
	if phoneCandidate(text, contactPhone) {
		return true
	}
	for _, candidate := range contactPhoneLetters.FindAllString(text, -1) {
		digits := 0
		for _, r := range candidate {
			if (r >= '0' && r <= '9') || r == 'O' || r == 'o' {
				digits++
			}
		}
		if digits >= 8 {
			return true
		}
	}
	return false
}

func phoneCandidate(text string, pattern *regexp.Regexp) bool {
	for _, candidate := range pattern.FindAllString(text, -1) {
		digits := 0
		for _, r := range candidate {
			if r >= '0' && r <= '9' {
				digits++
			}
		}
		if digits >= 8 {
			return true
		}
	}
	return false
}

func foldAtDot(text string) string {
	text = parenAt.ReplaceAllString(text, "@")
	text = parenDot.ReplaceAllString(text, ".")
	text = underAt.ReplaceAllString(text, "@")
	text = underDot.ReplaceAllString(text, ".")
	text = atDotAfterAt.ReplaceAllStringFunc(text, func(phrase string) string {
		return dotWord.ReplaceAllString(phrase, ".")
	})
	return atDotPhrase.ReplaceAllStringFunc(text, func(phrase string) string {
		phrase = atWord.ReplaceAllString(phrase, "@")
		return dotWord.ReplaceAllString(phrase, ".")
	})
}
