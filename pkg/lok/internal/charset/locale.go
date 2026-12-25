package charset

import "strings"

// languagePages maps the languages whose Windows code page is not Windows-1252
// to it, in their usual script.
var languagePages = map[string]Charset{
	"bs": Windows1250, "cs": Windows1250, "hr": Windows1250, "hu": Windows1250,
	"pl": Windows1250, "ro": Windows1250, "sk": Windows1250, "sl": Windows1250,
	"sq": Windows1250, "tk": Windows1250,

	"ba": Windows1251, "be": Windows1251, "bg": Windows1251, "kk": Windows1251,
	"ky": Windows1251, "mk": Windows1251, "mn": Windows1251, "ru": Windows1251,
	"sr": Windows1251, "tg": Windows1251, "tt": Windows1251, "uk": Windows1251,

	"el": Windows1253,

	"az": Windows1254, "ku": Windows1254, "tr": Windows1254, "uz": Windows1254,

	"he": Windows1255, "iw": Windows1255, "yi": Windows1255,

	"ar": Windows1256, "ckb": Windows1256, "fa": Windows1256, "ps": Windows1256,
	"sd": Windows1256, "ug": Windows1256, "ur": Windows1256,

	"et": Windows1257, "lt": Windows1257, "lv": Windows1257,

	"vi": Windows1258,
	"th": Windows874,

	"ja": Windows932,
	"ko": Windows949,
	"zh": GB18030,
}

// ForLocale returns the Windows code page of a BCP 47 language tag, such as
// Windows-1250 for "cs-CZ", or [Windows1252] when it is empty or names no other
// one. A script of the tag comes before its language: "sr-Latn" is
// Windows-1250.
func ForLocale(locale string) Charset {
	subtags := strings.Split(strings.ToLower(locale), "-")
	language := subtags[0]

	for _, subtag := range subtags[1:] {
		switch subtag {
		case "cyrl":
			return Windows1251
		case "arab":
			return Windows1256
		case "latn":
			if language == "sr" {
				return Windows1250
			}
		case "hant":
			return Windows950
		case "hans":
			return GB18030
		case "tw", "hk", "mo":
			if language == "zh" {
				return Windows950
			}
		}
	}

	page, ok := languagePages[language]
	if !ok {
		return Windows1252
	}

	return page
}
