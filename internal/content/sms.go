package content

import (
	"strings"
	"unicode/utf16"
)

// The GSM 03.38 alphabet. A character of the extension table takes two units.
const (
	gsmBasic = "@£$¥èéùìòÇ\nØø\rÅåΔ_ΦΓΛΩΠΨΣΘΞÆæßÉ !\"#¤%&'()*+,-./0123456789:;<=>?" +
		"¡ABCDEFGHIJKLMNOPQRSTUVWXYZÄÖÑÜ§¿abcdefghijklmnopqrstuvwxyzäöñüà"
	gsmExtension = "\f^{}\\[~]|€"
)

// SMSParts says how many SMS the text takes, and whether it has a character
// outside GSM-7, which makes every part hold less. No text takes no parts.
func SMSParts(text string) (parts int, unicode bool) {
	unicode = strings.ContainsFunc(text, func(r rune) bool { return gsmUnits(r) == 0 })
	// Units in a message of one part, and in each part of a longer one, which
	// also carries the header that joins them.
	single, each, units := 160, 153, gsmUnits
	if unicode {
		single, each, units = 70, 67, utf16.RuneLen
	}

	total, used := 0, 0
	for _, r := range text {
		n := units(r)
		total += n
		// A character is never split between two parts.
		if parts == 0 || used+n > each {
			parts, used = parts+1, 0
		}
		used += n
	}
	if total > 0 && total <= single {
		parts = 1
	}
	return parts, unicode
}

// gsmUnits is the size of r in GSM-7, or 0 if it has no place there.
func gsmUnits(r rune) int {
	switch {
	case strings.ContainsRune(gsmBasic, r):
		return 1
	case strings.ContainsRune(gsmExtension, r):
		return 2
	}
	return 0
}
