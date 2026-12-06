package charset

import (
	"fmt"

	"golang.org/x/text/encoding"
	"golang.org/x/text/encoding/charmap"
	"golang.org/x/text/encoding/japanese"
	"golang.org/x/text/encoding/korean"
	"golang.org/x/text/encoding/simplifiedchinese"
)

// CodingSystem defines how a DICOM []byte is translated into a utf8 string.
type CodingSystem struct {
	// VR="PN" is the only place where we potentially use all three
	// decoders.  For all other VR types, only Ideographic decoder is used.
	// See P3.5, 6.2.
	//
	// P3.5 6.1 is supposed to define the coding systems in detail.  But the
	// spec text is insanely obtuse and I couldn't tell what its meaning
	// after hours of trying. So I just copied what pydicom charset.py is
	// doing.
	Alphabetic  *encoding.Decoder
	Ideographic *encoding.Decoder
	Phonetic    *encoding.Decoder
}

// CodingSystemType defines the where the coding system is going to be
// used. This distinction is useful in Japanese, but of little use in other
// languages.
type CodingSystemType int

const (
	// AlphabeticCodingSystem is for writing a name in (English) alphabets.
	AlphabeticCodingSystem CodingSystemType = iota
	// IdeographicCodingSystem is for writing the name in the native writing
	// system (Kanji).
	IdeographicCodingSystem
	// PhoneticCodingSystem is for hirakana and/or katakana.
	PhoneticCodingSystem
)

// dicomEncodings maps DICOM Specific Character Set names directly to their
// pre-resolved encoding.Encoding. A nil encoding indicates UTF-8 (no decoder
// needed).
var dicomEncodings = map[string]encoding.Encoding{
	"":                charmap.Windows1252,
	"ISO_IR 6":        charmap.Windows1252,
	"ISO 2022 IR 6":   charmap.Windows1252,
	"ISO_IR 13":       japanese.ShiftJIS,
	"ISO 2022 IR 13":  japanese.ShiftJIS,
	"ISO_IR 100":      charmap.Windows1252,
	"ISO 2022 IR 100": charmap.Windows1252,
	"ISO_IR 101":      charmap.ISO8859_2,
	"ISO 2022 IR 101": charmap.ISO8859_2,
	"ISO_IR 109":      charmap.ISO8859_3,
	"ISO 2022 IR 109": charmap.ISO8859_3,
	"ISO_IR 110":      charmap.ISO8859_4,
	"ISO 2022 IR 110": charmap.ISO8859_4,
	"ISO_IR 126":      charmap.ISO8859_7,
	"ISO 2022 IR 126": charmap.ISO8859_7,
	"ISO_IR 127":      charmap.ISO8859_6,
	"ISO 2022 IR 127": charmap.ISO8859_6,
	"ISO_IR 138":      charmap.ISO8859_8,
	"ISO 2022 IR 138": charmap.ISO8859_8,
	"ISO_IR 144":      charmap.ISO8859_5,
	"ISO 2022 IR 144": charmap.ISO8859_5,
	"ISO_IR 148":      charmap.Windows1254,
	"ISO 2022 IR 148": charmap.Windows1254,
	"ISO 2022 IR 149": korean.EUCKR,
	"ISO 2022 IR 159": japanese.ISO2022JP,
	"ISO_IR 166":      charmap.Windows874,
	"ISO 2022 IR 166": charmap.Windows874,
	"ISO 2022 IR 87":  japanese.ISO2022JP,
	"ISO 2022 IR 58":  simplifiedchinese.GBK,
	"ISO_IR 192":      nil,
	"GB18030":         simplifiedchinese.GB18030,
	"GBK":             simplifiedchinese.GBK,
}

// Precomputed reference transformers for encodings that map all 7-bit ASCII
// bytes (< 0x80) identically to UTF-8. Escape-based encodings (ISO-2022-JP)
// and Shift_JIS are intentionally excluded.
var (
	windows1252Transformer = charmap.Windows1252.NewDecoder().Transformer
	iso8859_2Transformer   = charmap.ISO8859_2.NewDecoder().Transformer
	iso8859_3Transformer   = charmap.ISO8859_3.NewDecoder().Transformer
	iso8859_4Transformer   = charmap.ISO8859_4.NewDecoder().Transformer
	iso8859_5Transformer   = charmap.ISO8859_5.NewDecoder().Transformer
	iso8859_6Transformer   = charmap.ISO8859_6.NewDecoder().Transformer
	iso8859_7Transformer   = charmap.ISO8859_7.NewDecoder().Transformer
	iso8859_8Transformer   = charmap.ISO8859_8.NewDecoder().Transformer
	windows1254Transformer = charmap.Windows1254.NewDecoder().Transformer
	windows874Transformer  = charmap.Windows874.NewDecoder().Transformer
	gbkTransformer         = simplifiedchinese.GBK.NewDecoder().Transformer
	gb18030Transformer     = simplifiedchinese.GB18030.NewDecoder().Transformer
)

// IsASCIITransparent reports whether d decodes any byte slice containing only
// 7-bit ASCII bytes (< 0x80) identically to UTF-8 without transformation.
// It returns true when d is nil (UTF-8) and false for escape-based or
// non-ASCII-transparent encodings (such as ISO-2022-JP and Shift_JIS).
func IsASCIITransparent(d *encoding.Decoder) bool {
	if d == nil {
		return true
	}
	switch d.Transformer {
	case windows1252Transformer,
		iso8859_2Transformer,
		iso8859_3Transformer,
		iso8859_4Transformer,
		iso8859_5Transformer,
		iso8859_6Transformer,
		iso8859_7Transformer,
		iso8859_8Transformer,
		windows1254Transformer,
		windows874Transformer,
		gbkTransformer,
		gb18030Transformer:
		return true
	default:
		return false
	}
}

// ParseSpecificCharacterSet converts DICOM character encoding names, such as
// "ISO-IR 100" to encoding.Decoder(s). It will return nil, nil for the default (UTF-8)
// encoding. Cf. P3.2 D.6.2.
// https://dicom.nema.org/medical/dicom/2016d/output/chtml/part02/sect_D.6.2.html
func ParseSpecificCharacterSet(encodingNames []string) (CodingSystem, error) {
	var decoders [3]*encoding.Decoder
	for i, name := range encodingNames {
		enc, ok := dicomEncodings[name]
		if !ok {
			// TODO(saito) Support more encodings.
			return CodingSystem{}, fmt.Errorf("ParseSpecificCharacterSet: Unknown character set '%s'. Assuming utf-8", name)
		}
		if i < 3 && enc != nil {
			decoders[i] = enc.NewDecoder()
		}
	}
	switch len(encodingNames) {
	case 0:
		return CodingSystem{nil, nil, nil}, nil
	case 1:
		return CodingSystem{decoders[0], decoders[0], decoders[0]}, nil
	case 2:
		return CodingSystem{decoders[0], decoders[1], decoders[1]}, nil
	default:
		return CodingSystem{decoders[0], decoders[1], decoders[2]}, nil
	}
}
