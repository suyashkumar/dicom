package charset

import (
	"testing"

	"golang.org/x/text/encoding/japanese"
)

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
	if cs.Alphabetic == nil || cs.Ideographic == nil || cs.Phonetic == nil {
		t.Fatalf("expected non-nil UTF-8 decoders for ISO_IR 192, got %+v", cs)
	}
	if cs.transparentIdeographic != cs.Ideographic {
		t.Fatal("expected ISO_IR 192 to be ASCII-transparent")
	}

	// Direct caller compatibility: cs.Ideographic.Bytes must work and replace invalid UTF-8 with U+FFFD.
	gotDirect, err := cs.Ideographic.Bytes([]byte{'a', 0xff, 'b'})
	if err != nil {
		t.Fatalf("ISO_IR 192 Ideographic.Bytes error: %v", err)
	}
	if string(gotDirect) != "a\ufffdb" {
		t.Errorf("ISO_IR 192 Ideographic.Bytes = %q, want %q", string(gotDirect), "a\ufffdb")
	}

	// DecodeIdeographic must preserve U+FFFD replacement on invalid non-ASCII UTF-8 bytes.
	gotDecoded, err := cs.DecodeIdeographic([]byte{'a', 0xff, 'b'})
	if err != nil {
		t.Fatalf("ISO_IR 192 DecodeIdeographic error: %v", err)
	}
	if gotDecoded != "a\ufffdb" {
		t.Errorf("ISO_IR 192 DecodeIdeographic = %q, want %q", gotDecoded, "a\ufffdb")
	}

	// Pure ASCII must bypass the decoder (only 1 alloc for the returned string).
	ascii := []byte("1.2.840.10008.1.2.1")
	gotASCII, err := cs.DecodeIdeographic(ascii)
	if err != nil || gotASCII != string(ascii) {
		t.Fatalf("ISO_IR 192 DecodeIdeographic(ascii) = (%q, %v), want %q", gotASCII, err, string(ascii))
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
			if cs.transparentIdeographic != cs.Ideographic {
				t.Errorf("expected %q to be ASCII-transparent", name)
			}
			out, err := cs.Ideographic.Bytes(ascii)
			if err != nil {
				t.Fatalf("decoder(%q).Bytes(ascii) error: %v", name, err)
			}
			if string(out) != string(ascii) {
				t.Errorf("decoder(%q) altered 7-bit ASCII bytes", name)
			}
			got, err := cs.DecodeIdeographic(ascii)
			if err != nil || got != string(ascii) {
				t.Errorf("DecodeIdeographic(%q) = (%q, %v), want verbatim ASCII", name, got, err)
			}
		})
	}

	// Verify ISO_IR 100 non-ASCII Latin-1 decoding.
	cs100, err := ParseSpecificCharacterSet([]string{"ISO_IR 100"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	gotLatin1, err := cs100.DecodeIdeographic([]byte{'M', 0xfc, 'l', 'l', 'e', 'r'})
	if err != nil {
		t.Fatalf("decode error: %v", err)
	}
	if gotLatin1 != "Müller" {
		t.Errorf("ISO_IR 100 decoded %q, want %q", gotLatin1, "Müller")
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
			if cs.transparentIdeographic != nil {
				t.Errorf("expected %q NOT to be ASCII-transparent", name)
			}
		})
	}

	// Verify ISO 2022 IR 87 decodes pure-7-bit escape sequences properly.
	csJP, err := ParseSpecificCharacterSet([]string{"ISO 2022 IR 87"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if gotEmpty, err := csJP.DecodeIdeographic(nil); err != nil || gotEmpty != "" {
		t.Fatalf("ISO 2022 IR 87 DecodeIdeographic(nil) = (%q, %v), want (\"\", nil)", gotEmpty, err)
	}
	// ESC $ B ; 3 E D ESC ( B -> "山田" (all bytes < 0x80!).
	jpBytes := []byte{0x1b, '$', 'B', ';', '3', 'E', 'D', 0x1b, '(', 'B'}
	gotJP, err := csJP.DecodeIdeographic(jpBytes)
	if err != nil {
		t.Fatalf("ISO 2022 IR 87 decode error: %v", err)
	}
	if gotJP != "山田" {
		t.Errorf("ISO 2022 IR 87 decoded %q, want %q", gotJP, "山田")
	}

	// Manually constructed CodingSystem literal (zero transparentIdeographic)
	// must safely invoke the decoder even on 7-bit inputs.
	manualJP := CodingSystem{Ideographic: japanese.ISO2022JP.NewDecoder()}
	gotManual, err := manualJP.DecodeIdeographic(jpBytes)
	if err != nil || gotManual != "山田" {
		t.Errorf("manual CodingSystem DecodeIdeographic = (%q, %v), want %q", gotManual, err, "山田")
	}

	// Mutating Ideographic after ParseSpecificCharacterSet must NOT bypass the new decoder.
	mutated := cs100
	mutated.Ideographic = japanese.ISO2022JP.NewDecoder()
	gotMutated, err := mutated.DecodeIdeographic(jpBytes)
	if err != nil || gotMutated != "山田" {
		t.Errorf("mutated CodingSystem DecodeIdeographic = (%q, %v), want %q", gotMutated, err, "山田")
	}
}

func TestParseSpecificCharacterSet_MultiAndUnknown(t *testing.T) {
	cs2, err := ParseSpecificCharacterSet([]string{"ISO_IR 192", "ISO_IR 100"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cs2.Alphabetic == nil || cs2.Ideographic == nil || cs2.Phonetic != cs2.Ideographic || cs2.transparentIdeographic != cs2.Ideographic {
		t.Errorf("unexpected 2-entry CodingSystem: %+v", cs2)
	}

	cs3, err := ParseSpecificCharacterSet([]string{"ISO_IR 192", "ISO 2022 IR 87", "ISO_IR 100"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cs3.Alphabetic == nil || cs3.Ideographic == nil || cs3.Phonetic == nil || cs3.Ideographic == cs3.Phonetic {
		t.Errorf("unexpected 3-entry CodingSystem: %+v", cs3)
	}
	if cs3.transparentIdeographic != nil {
		t.Errorf("expected non-transparent Ideographic for ISO 2022 IR 87")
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
			if _, err := ParseSpecificCharacterSet(names); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("ISO_IR_192", func(b *testing.B) {
		names := []string{"ISO_IR 192"}
		for i := 0; i < b.N; i++ {
			if _, err := ParseSpecificCharacterSet(names); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("Multi3", func(b *testing.B) {
		names := []string{"ISO 2022 IR 6", "ISO 2022 IR 87", "ISO 2022 IR 159"}
		for i := 0; i < b.N; i++ {
			if _, err := ParseSpecificCharacterSet(names); err != nil {
				b.Fatal(err)
			}
		}
	})
}
