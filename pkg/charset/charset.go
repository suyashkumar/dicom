package charset

import (
	"fmt"

	"golang.org/x/text/encoding"
	"golang.org/x/text/encoding/charmap"
	"golang.org/x/text/encoding/japanese"
	"golang.org/x/text/encoding/korean"
	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/encoding/unicode"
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

	// transparentIdeographic records the Ideographic decoder pointer when
	// ParseSpecificCharacterSet constructed it from an ASCII-transparent
	// encoding. Comparing against Ideographic ensures mutating Ideographic
	// after ParseSpecificCharacterSet cannot silently bypass the new decoder.
	// Zero value (nil) is safe for manually constructed CodingSystem values.
	transparentIdeographic *encoding.Decoder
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

type dicomEncoding struct {
	enc              encoding.Encoding
	asciiTransparent bool
}

// dicomEncodings maps DICOM Specific Character Set names directly to their
// pre-resolved encoding.Encoding and whether all 7-bit ASCII bytes (< 0x80)
// decode identically to UTF-8 without transformation. Escape-based encodings
// (ISO-2022-JP), Shift_JIS, and EUC-KR are marked false.
var dicomEncodings = map[string]dicomEncoding{
	"":                {charmap.Windows1252, true},
	"ISO_IR 6":        {charmap.Windows1252, true},
	"ISO 2022 IR 6":   {charmap.Windows1252, true},
	"ISO_IR 13":       {japanese.ShiftJIS, false},
	"ISO 2022 IR 13":  {japanese.ShiftJIS, false},
	"ISO_IR 100":      {charmap.Windows1252, true},
	"ISO 2022 IR 100": {charmap.Windows1252, true},
	"ISO_IR 101":      {charmap.ISO8859_2, true},
	"ISO 2022 IR 101": {charmap.ISO8859_2, true},
	"ISO_IR 109":      {charmap.ISO8859_3, true},
	"ISO 2022 IR 109": {charmap.ISO8859_3, true},
	"ISO_IR 110":      {charmap.ISO8859_4, true},
	"ISO 2022 IR 110": {charmap.ISO8859_4, true},
	"ISO_IR 126":      {charmap.ISO8859_7, true},
	"ISO 2022 IR 126": {charmap.ISO8859_7, true},
	"ISO_IR 127":      {charmap.ISO8859_6, true},
	"ISO 2022 IR 127": {charmap.ISO8859_6, true},
	"ISO_IR 138":      {charmap.ISO8859_8, true},
	"ISO 2022 IR 138": {charmap.ISO8859_8, true},
	"ISO_IR 144":      {charmap.ISO8859_5, true},
	"ISO 2022 IR 144": {charmap.ISO8859_5, true},
	"ISO_IR 148":      {charmap.Windows1254, true},
	"ISO 2022 IR 148": {charmap.Windows1254, true},
	"ISO 2022 IR 149": {korean.EUCKR, false},
	"ISO 2022 IR 159": {japanese.ISO2022JP, false},
	"ISO_IR 166":      {charmap.Windows874, true},
	"ISO 2022 IR 166": {charmap.Windows874, true},
	"ISO 2022 IR 87":  {japanese.ISO2022JP, false},
	"ISO 2022 IR 58":  {simplifiedchinese.GBK, true},
	"ISO_IR 192":      {unicode.UTF8, true},
	"GB18030":         {simplifiedchinese.GB18030, true},
	"GBK":             {simplifiedchinese.GBK, true},
}

func isASCII(data []byte) bool {
	for _, b := range data {
		if b >= 0x80 {
			return false
		}
	}
	return true
}

// DecodeIdeographic decodes b using the Ideographic decoder (or treats b as
// UTF-8 when Ideographic is nil). For ASCII-transparent encodings returned by
// ParseSpecificCharacterSet, pure 7-bit ASCII inputs bypass the decoder.
func (c CodingSystem) DecodeIdeographic(b []byte) (string, error) {
	if len(b) == 0 || c.Ideographic == nil || (c.Ideographic == c.transparentIdeographic && isASCII(b)) {
		return string(b), nil
	}
	decoded, err := c.Ideographic.Bytes(b)
	if err != nil {
		return "", err
	}
	return string(decoded), nil
}

// ParseSpecificCharacterSet converts DICOM character encoding names, such as
// "ISO-IR 100" to encoding.Decoder(s). It will return nil, nil for the default (UTF-8)
// encoding. Cf. P3.2 D.6.2.
// https://dicom.nema.org/medical/dicom/2016d/output/chtml/part02/sect_D.6.2.html
func ParseSpecificCharacterSet(encodingNames []string) (CodingSystem, error) {
	var decoders [3]*encoding.Decoder
	var transparent [3]bool
	for i, name := range encodingNames {
		spec, ok := dicomEncodings[name]
		if !ok {
			// TODO(saito) Support more encodings.
			return CodingSystem{}, fmt.Errorf("ParseSpecificCharacterSet: Unknown character set '%s'. Assuming utf-8", name)
		}
		if i < 3 {
			decoders[i] = spec.enc.NewDecoder()
			transparent[i] = spec.asciiTransparent
		}
	}
	var cs CodingSystem
	var transparentIdx int
	switch len(encodingNames) {
	case 0:
		return cs, nil
	case 1:
		cs = CodingSystem{
			Alphabetic:  decoders[0],
			Ideographic: decoders[0],
			Phonetic:    decoders[0],
		}
		transparentIdx = 0
	case 2:
		cs = CodingSystem{
			Alphabetic:  decoders[0],
			Ideographic: decoders[1],
			Phonetic:    decoders[1],
		}
		transparentIdx = 1
	default:
		cs = CodingSystem{
			Alphabetic:  decoders[0],
			Ideographic: decoders[1],
			Phonetic:    decoders[2],
		}
		transparentIdx = 1
	}
	if transparent[transparentIdx] {
		cs.transparentIdeographic = cs.Ideographic
	}
	return cs, nil
}
