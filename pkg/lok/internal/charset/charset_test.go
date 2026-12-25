package charset

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"strings"
	"testing"
	"testing/iotest"
	"unicode/utf16"
)

// encode writes text, in UTF-8, in the encoding c.
func encode(t *testing.T, c Charset, text string) []byte {
	t.Helper()

	encoded, err := encodings[c].NewEncoder().Bytes([]byte(text))
	if err != nil {
		t.Fatalf("encoding %q: %v", text, err)
	}

	return encoded
}

func encodeUTF16(text string, bigEndian bool) []byte {
	order := binary.AppendByteOrder(binary.LittleEndian)
	if bigEndian {
		order = binary.BigEndian
	}

	var encoded []byte
	for _, unit := range utf16.Encode([]rune("\ufeff" + text)) {
		encoded = order.AppendUint16(encoded, unit)
	}

	return encoded
}

func detect(t *testing.T, text []byte, locale string) Charset {
	t.Helper()

	got, err := Detect(bytes.NewReader(text), locale)
	if err != nil {
		t.Fatalf("Detect: %v", err)
	}

	return got
}

// TestDetect pins the order of the rules.
func TestDetect(t *testing.T) {
	french := encode(t, Windows1252, "Déjà été à Noël")
	russian := encode(t, Windows1251, "Привет, мир")
	japanese := encode(t, Windows932, "請求書、テスト")

	tests := []struct {
		name   string
		text   []byte
		locale string
		want   Charset
	}{
		{"empty", nil, "", ASCII},
		{"empty, with a locale", nil, "ja", ASCII},
		{"ASCII", []byte("a;b\n1;2\n"), "ru", ASCII},
		{"UTF-8", []byte("Déjà été"), "", UTF8},
		{"UTF-8 comes before the locale", []byte("Déjà été"), "ru", UTF8},
		{"UTF-8 mark", []byte("\xef\xbb\xbfabc"), "ru", UTF8BOM},
		{"UTF-8 mark before an invalid text", []byte("\xef\xbb\xbf\xe9"), "", UTF8BOM},
		{"UTF-16, little endian", encodeUTF16("Déjà", false), "ru", UTF16},
		{"UTF-16, big endian", encodeUTF16("Déjà", true), "", UTF16},
		{"NUL byte", []byte("PK\x03\x04\x00\xe9"), "ru", Binary},
		{"NUL byte after an accent", append(bytes.Clone(french), 0), "", Binary},
		{"cut UTF-8 character", []byte("caf\xc3"), "", Windows1252},
		{"Western", french, "", Windows1252},
		{"Western locale", french, "fr-FR", Windows1252},
		{"locale", russian, "ru-RU", Windows1251},
		{"the locale comes before the look", french, "ru-RU", Windows1251},
		{"multi-byte locale", japanese, "ja-JP", Windows932},
		{"text not valid in the multi-byte locale", french, "ja-JP", Windows1252},
		{"no locale", russian, "", Unknown},
		{"locale of another page", russian, "fr", Unknown},
		{"no locale, multi-byte", japanese, "", Unknown},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := detect(t, tt.text, tt.locale); got != tt.want {
				t.Errorf("Detect() = %d, want %d", got, tt.want)
			}
		})
	}
}

// westernSamples and foreignSamples are lines of text, each checked on its own.
var (
	westernSamples = map[Charset][]string{
		Windows1252: {
			"Tous les êtres humains naissent libres et égaux en dignité et en droits.",
			"été", "Déjà été", "à", "où çà", "Prénom;Ville;Âge", "Zoé;Orléans;32", "ÉTÉ À NOËL",
			"Référence : 25 € — « été »", "Élève créée",
			"Alle Menschen sind frei und gleich an Würde und Rechten geboren.",
			"Größe: 12 m²", "Überweisung für Müller", "Öl;Äpfel;Übung", "Ä;Ö;Ü", "„Größe“ – ‚Maß‘",
			"Año", "¿Qué? ¡Sí!", "niño, mañana, 5 €", "É à mão", "Situação;Ação",
			"Alla människor är födda fria och lika i värde", "å", "Ål;Öl;Ärta", "Þór",
			"5 €", "25 °C ± 2", "½ ¼ ¾", "© 2026 — ™", "• … “x”", "€€€", "£5;£6",
		},
		Windows1250: {"Wszyscy ludzie rodzą się wolni i równi pod względem swej godności", "Zażółć gęślą jaźń", "Příliš žluťoučký kůň"},
		Windows1254: {"Bütün insanlar hür, haysiyet ve haklar bakımından eşit doğarlar.", "İstanbul şubesi"},
		Windows1257: {"Visi žmonės gimsta laisvi ir lygūs savo orumu ir teisėmis."},
	}

	foreignSamples = map[Charset][]string{
		Windows1251: {
			"Все люди рождаются свободными и равными", "Имя;Цена", "Москва", "ООО", "Счёт № 5 от 25.12.2026 «Ромашка»",
			"Total report 2026 for the customer: Москва and Казань office",
			"Name;City;Note\nAlice;Paris;ok\nBob;Москва;ok",
		},
		Windows1253: {"Όλοι οι άνθρωποι γεννιούνται ελεύθεροι", "Τιμολόγιο", "Αθήνα;5"},
		Windows1255: {"כל בני האדם נולדו בני חורין", "שם;מחיר"},
		Windows1256: {"يولد جميع الناس أحرارا متساوين", "الاسم;السعر"},
		Windows874:  {"มนุษย์ทั้งหลายเกิดมามีอิสระ", "ชื่อ;ราคา", "กรุงเทพ"},
		Windows932: {
			"すべての人間は、生まれながらにして自由であり、", "テスト", "ソフトウェア", "東京;大阪", "売上;機能", "ﾃｽﾄ",
			"名前;価格\nABC;100", "Order 12 for 東京 customer",
		},
		GB18030:    {"人人生而自由,在尊严和权利上一律平等。", "发票", "北京", "Order 12 for 北京 customer"},
		Windows950: {"人人生而自由,在尊嚴和權利上一律平等。", "中文", "發票;價格"},
		Windows949: {"모든 인간은 태어날 때부터 자유로우며", "안녕하세요", "서울"},
	}
)

// TestDetect_Look pins what looks Western without a locale, one short line at a
// time.
func TestDetect_Look(t *testing.T) {
	for _, group := range []struct {
		want    Charset
		samples map[Charset][]string
	}{{Windows1252, westernSamples}, {Unknown, foreignSamples}} {
		for page, lines := range group.samples {
			for _, line := range append(lines, strings.Join(lines, "\n")) {
				if got := detect(t, encode(t, page, line), ""); got != group.want {
					t.Errorf("Detect(%q in %d) = %d, want %d", line, page, got, group.want)
				}
			}
		}
	}
}

// TestDetect_Chunks pins that the result does not depend on how the text comes,
// with a character cut by every read and by the end of a chunk.
func TestDetect_Chunks(t *testing.T) {
	filler := strings.Repeat("a", chunkSize-1)

	tests := []struct {
		name   string
		text   []byte
		locale string
		want   Charset
	}{
		{"UTF-8 across chunks", []byte(filler + "é€😀"), "", UTF8},
		{"UTF-8, first accent in a later chunk", []byte(strings.Repeat(filler+"\n", 3) + "é"), "", UTF8},
		{"invalid UTF-8 across chunks", append([]byte(filler), "\xe2\x82 "...), "", Windows1252},
		{"Shift_JIS across chunks", append([]byte(filler), encode(t, Windows932, "東京 日本語")...), "ja", Windows932},
		{"Russian word across chunks", append([]byte(filler[:chunkSize-3]+" "), encode(t, Windows1251, "Москва")...), "", Unknown},
		{"NUL in a later chunk", []byte(filler + "\n\xe9\x00"), "", Binary},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for name, r := range map[string]io.Reader{
				"whole":    bytes.NewReader(tt.text),
				"by bytes": iotest.OneByteReader(bytes.NewReader(tt.text)),
			} {
				got, err := Detect(r, tt.locale)
				if err != nil {
					t.Fatalf("%s: %v", name, err)
				}

				if got != tt.want {
					t.Errorf("%s: Detect() = %d, want %d", name, got, tt.want)
				}
			}
		})
	}
}

func TestDetect_ReadError(t *testing.T) {
	want := errors.New("disk")

	_, err := Detect(io.MultiReader(strings.NewReader("a"), iotest.ErrReader(want)), "")
	if !errors.Is(err, want) {
		t.Fatalf("Detect() = %v, want %v", err, want)
	}
}

func TestForLocale(t *testing.T) {
	for locale, want := range map[string]Charset{
		"": Windows1252, "fr-FR": Windows1252, "en": Windows1252, "xx": Windows1252,
		"cs-CZ": Windows1250, "PL": Windows1250, "sr-Latn-RS": Windows1250, "sr-Latn": Windows1250,
		"sr-RS": Windows1251, "ru": Windows1251, "az-Cyrl": Windows1251, "uz-Cyrl-UZ": Windows1251,
		"el-GR": Windows1253, "tr-TR": Windows1254, "az": Windows1254, "he-IL": Windows1255,
		"ar-SA": Windows1256, "ku-Arab": Windows1256, "lt-LT": Windows1257, "vi-VN": Windows1258,
		"th-TH": Windows874, "ja-JP": Windows932, "ko-KR": Windows949,
		"zh": GB18030, "zh-CN": GB18030, "zh-Hans-HK": GB18030, "zh-SG": GB18030,
		"zh-TW": Windows950, "zh-HK": Windows950, "zh-MO": Windows950, "zh-Hant": Windows950,
		"en-HK": Windows1252, "pt-MO": Windows1252,
	} {
		if got := ForLocale(locale); got != want {
			t.Errorf("ForLocale(%q) = %d, want %d", locale, got, want)
		}
	}
}

// TestHead pins the start of a text in each kind of encoding.
func TestHead(t *testing.T) {
	tests := []struct {
		name string
		c    Charset
		text string
		want string
	}{
		{"ASCII", ASCII, "ab", "ab"},
		{"UTF-8", UTF8, "é", "é"},
		{"UTF-8 with a mark", UTF8BOM, "\xef\xbb\xbfé", "é"},
		{"UTF-16, little endian", UTF16, "\xff\xfe\xe9\x00", "é"},
		{"UTF-16, big endian", UTF16, "\xfe\xff\x00\xe9", "é"},
		{"code page", Windows1251, "\xcc", "М"},
		{"unknown", Unknown, "a\xcc", "a\xcc"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Head([]byte(tt.text), tt.c); got != tt.want {
				t.Errorf("Head(%q) = %q, want %q", tt.text, got, tt.want)
			}
		})
	}
}

func TestWriteUTF8(t *testing.T) {
	for c, text := range map[Charset]string{
		UTF8:        "Déjà 日本",
		Windows1252: "Déjà “été” €",
		Windows1251: "Привет",
		Windows932:  "請求書",
		GB18030:     "发票",
	} {
		var out bytes.Buffer
		if err := WriteUTF8(&out, bytes.NewReader(encode(t, c, text)), c); err != nil {
			t.Fatalf("WriteUTF8(%d): %v", c, err)
		}

		if want := utf8BOM + text; out.String() != want {
			t.Errorf("WriteUTF8(%d) = %q, want %q", c, out.String(), want)
		}
	}

	for _, c := range []Charset{Unknown, Binary, ASCII, UTF8BOM, UTF16} {
		if c.Convertible() {
			t.Errorf("Convertible(%d) = true, want false", c)
		}

		if err := WriteUTF8(io.Discard, strings.NewReader("a"), c); err == nil {
			t.Errorf("WriteUTF8(%d) = nil, want an error", c)
		}
	}
}

func FuzzDetect(f *testing.F) {
	f.Add([]byte("Déjà"), "ja")
	f.Add([]byte("\x81"), "zh-TW")
	f.Add([]byte("\xff\xfe\x00"), "ru")

	f.Fuzz(func(t *testing.T, text []byte, locale string) {
		whole, err := Detect(bytes.NewReader(text), locale)
		if err != nil {
			t.Fatal(err)
		}

		cut, err := Detect(iotest.OneByteReader(bytes.NewReader(text)), locale)
		if err != nil || cut != whole {
			t.Fatalf("Detect() by bytes = %d, %v, want %d", cut, err, whole)
		}

		if whole.Convertible() {
			if err := WriteUTF8(io.Discard, bytes.NewReader(text), whole); err != nil {
				t.Fatal(err)
			}
		}
	})
}
