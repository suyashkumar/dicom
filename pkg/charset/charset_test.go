package charset

import (
	"testing"

	"golang.org/x/text/encoding"
	"golang.org/x/text/transform"
)

// uncomparableTransformer has a slice field so interface equality panics if
// compared against another value of the same dynamic type, ensuring
// IsASCIITransparent handles arbitrary third-party transformers safely.
type uncomparableTransformer struct {
	transform.NopResetter
	state []byte
}

func (uncomparableTransformer) Transform(dst, src []byte, atEOF bool) (int, int, error) {
	n := copy(dst, src)
	return n, n, nil
}

func TestParseSpecificCharacterSet_EmptyAndUTF8(t *testing.T) {
	cs, err := ParseSpecificCharacterSet(nil)
	if err != nil {
		t.Fatalf("unexpected error for empty slice: %v", err)
	}
	if cs.Alphabetic != nil || cs.Ideographic != nil || cs.Phonetic != nil {
		t.Fatalf("expected all nil decoders for empty slice, got %+v", cs)
	}

	cs, err = ParseSpecificCharacterSet([]string{"ISO_IR 192"})
	if err != nil {
		t.Fatalf("unexpected error for ISO_IR 192: %v", err)
	}
	if cs.Alphabetic != nil || cs.Ideographic != nil || cs.Phonetic != nil {
		t.Fatalf("expected all nil decoders for ISO_IR 192 (UTF-8), got %+v", cs)
	}
	if !IsASCIITransparent(cs.Ideographic) {
		t.Fatal("expected nil decoder to be ASCII-transparent")
	}

	names := []string{"ISO_IR 192"}
	allocs := testing.AllocsPerRun(100, func() {
		_, _ = ParseSpecificCharacterSet(names)
	})
	if allocs != 0 {
		t.Errorf("ParseSpecificCharacterSet(ISO_IR 192) allocated %.1f times, want 0", allocs)
	}
}

func TestParseSpecificCharacterSet_ASCIITransparencyAndDecoding(t *testing.T) {
	transparentSets := []string{
		"",
		"ISO_IR 6",
		"ISO_IR 100",
		"ISO_IR 101",
		"ISO_IR 109",
		"ISO_IR 110",
		"ISO_IR 126",
		"ISO_IR 127",
		"ISO_IR 138",
		"ISO_IR 144",
		"ISO_IR 148",
		"ISO_IR 166",
		"ISO_IR 192",
		"GBK",
		"GB18030",
	}

	ascii := make([]byte, 128)
	for i := range ascii {
		ascii[i] = byte(i)
	}

	for _, name := range transparentSets {
		t.Run(name, func(t *testing.T) {
			cs, err := ParseSpecificCharacterSet([]string{name})
			if err != nil {
				t.Fatalf("ParseSpecificCharacterSet(%q) error: %v", name, err)
			}
			if !IsASCIITransparent(cs.Ideographic) {
				t.Errorf("expected %q to be ASCII-transparent", name)
			}
			if cs.Ideographic != nil {
				out, err := cs.Ideographic.Bytes(ascii)
				if err != nil {
					t.Fatalf("decoder(%q).Bytes(ascii) error: %v", name, err)
				}
				if string(out) != string(ascii) {
					t.Errorf("decoder(%q) altered 7-bit ASCII bytes", name)
				}
			}
		})
	}

	// Verify ISO_IR 100 non-ASCII Latin-1 decoding.
	cs100, err := ParseSpecificCharacterSet([]string{"ISO_IR 100"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	gotLatin1, err := cs100.Ideographic.Bytes([]byte{'M', 0xfc, 'l', 'l', 'e', 'r'})
	if err != nil {
		t.Fatalf("decode error: %v", err)
	}
	if string(gotLatin1) != "Müller" {
		t.Errorf("ISO_IR 100 decoded %q, want %q", string(gotLatin1), "Müller")
	}

	// Verify non-ASCII-transparent encodings are reported as false.
	nonTransparentSets := []string{
		"ISO 2022 IR 87",
		"ISO 2022 IR 159",
		"ISO_IR 13",
		"ISO 2022 IR 13",
		"ISO 2022 IR 149",
	}
	for _, name := range nonTransparentSets {
		t.Run("non_transparent_"+name, func(t *testing.T) {
			cs, err := ParseSpecificCharacterSet([]string{name})
			if err != nil {
				t.Fatalf("ParseSpecificCharacterSet(%q) error: %v", name, err)
			}
			if IsASCIITransparent(cs.Ideographic) {
				t.Errorf("expected %q NOT to be ASCII-transparent", name)
			}
		})
	}

	// Verify ISO 2022 IR 87 decodes pure-7-bit escape sequences properly.
	csJP, err := ParseSpecificCharacterSet([]string{"ISO 2022 IR 87"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	// ESC $ B ; 3 E D ESC ( B -> "山田" (all bytes < 0x80!).
	jpBytes := []byte{0x1b, '$', 'B', ';', '3', 'E', 'D', 0x1b, '(', 'B'}
	gotJP, err := csJP.Ideographic.Bytes(jpBytes)
	if err != nil {
		t.Fatalf("ISO 2022 IR 87 decode error: %v", err)
	}
	if string(gotJP) != "山田" {
		t.Errorf("ISO 2022 IR 87 decoded %q, want %q", string(gotJP), "山田")
	}
}

func TestIsASCIITransparent_CustomUncomparableTransformer(t *testing.T) {
	dec := &encoding.Decoder{Transformer: uncomparableTransformer{state: []byte{1}}}
	if IsASCIITransparent(dec) {
		t.Error("expected custom transformer to return false")
	}
}

func TestParseSpecificCharacterSet_MultiAndUnknown(t *testing.T) {
	cs2, err := ParseSpecificCharacterSet([]string{"ISO_IR 192", "ISO_IR 100"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cs2.Alphabetic != nil || cs2.Ideographic == nil || cs2.Phonetic != cs2.Ideographic {
		t.Errorf("unexpected 2-entry CodingSystem: %+v", cs2)
	}

	cs3, err := ParseSpecificCharacterSet([]string{"ISO_IR 192", "ISO_IR 100", "ISO 2022 IR 87"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cs3.Alphabetic != nil || cs3.Ideographic == nil || cs3.Phonetic == nil || cs3.Ideographic == cs3.Phonetic {
		t.Errorf("unexpected 3-entry CodingSystem: %+v", cs3)
	}

	// Valid 4th entry succeeds without allocating extra decoders.
	_, err = ParseSpecificCharacterSet([]string{"ISO_IR 192", "ISO_IR 100", "ISO 2022 IR 87", "GBK"})
	if err != nil {
		t.Fatalf("unexpected error for 4 valid entries: %v", err)
	}

	// Unknown entry at index >= 3 must still fail validation.
	_, err = ParseSpecificCharacterSet([]string{"ISO_IR 192", "ISO_IR 100", "ISO 2022 IR 87", "UNKNOWN_CHARSET"})
	if err == nil {
		t.Fatal("expected error for unknown charset at index 3, got nil")
	}

	// Unknown entry at index 0 fails.
	_, err = ParseSpecificCharacterSet([]string{"UNKNOWN"})
	if err == nil {
		t.Fatal("expected error for unknown charset, got nil")
	}
}

func BenchmarkParseSpecificCharacterSet(b *testing.B) {
	b.Run("ISO_IR_100", func(b *testing.B) {
		names := []string{"ISO_IR 100"}
		for i := 0; i < b.N; i++ {
			_, _ = ParseSpecificCharacterSet(names)
		}
	})
	b.Run("ISO_IR_192", func(b *testing.B) {
		names := []string{"ISO_IR 192"}
		for i := 0; i < b.N; i++ {
			_, _ = ParseSpecificCharacterSet(names)
		}
	})
	b.Run("Multi3", func(b *testing.B) {
		names := []string{"ISO 2022 IR 6", "ISO 2022 IR 87", "ISO 2022 IR 159"}
		for i := 0; i < b.N; i++ {
			_, _ = ParseSpecificCharacterSet(names)
		}
	})
}
