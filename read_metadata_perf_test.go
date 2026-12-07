package dicom

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"math"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/suyashkumar/dicom/pkg/charset"
	"github.com/suyashkumar/dicom/pkg/dicomio"
	"github.com/suyashkumar/dicom/pkg/tag"
	"github.com/suyashkumar/dicom/pkg/vrraw"
)

func TestReadVR_ExplicitAndImplicit(t *testing.T) {
	allVRs := []string{
		vrraw.ApplicationEntity, vrraw.AgeString, vrraw.AttributeTag,
		vrraw.CodeString, vrraw.Date, vrraw.DecimalString, vrraw.DateTime,
		vrraw.FloatingPointSingle, vrraw.FloatingPointDouble, vrraw.IntegerString,
		vrraw.LongString, vrraw.LongText, vrraw.OtherByte, vrraw.OtherDouble,
		vrraw.OtherFloat, vrraw.OtherLong, vrraw.OtherVeryLong, vrraw.OtherWord,
		vrraw.PersonName, vrraw.ShortString, vrraw.SignedLong, vrraw.Sequence,
		vrraw.SignedShort, vrraw.ShortText, vrraw.SignedVeryLong, vrraw.Time,
		vrraw.UnlimitedCharacters, vrraw.UniqueIdentifier, vrraw.UnsignedLong,
		vrraw.Unknown, vrraw.UniversalResourceIdentifier, vrraw.UnsignedShort,
		vrraw.UnlimitedText, vrraw.UnsignedVeryLong,
	}

	var buf bytes.Buffer
	for _, vr := range allVRs {
		buf.WriteString(vr)
	}
	buf.WriteString("ZZ") // unknown explicit VR fallback

	for _, bo := range []binary.ByteOrder{binary.LittleEndian, binary.BigEndian} {
		br := bufio.NewReader(bytes.NewReader(buf.Bytes()))
		_, _ = br.Peek(1)
		raw := dicomio.NewReader(br, bo, int64(buf.Len()))
		// Even with an escape-based charset configured, explicit VR must bypass charset decoding.
		cs, err := charset.ParseSpecificCharacterSet([]string{"ISO 2022 IR 87"})
		if err != nil {
			t.Fatal(err)
		}
		raw.SetCodingSystem(cs)
		r := &reader{rawReader: raw}

		for _, want := range allVRs {
			got, err := r.readVR(false, tag.PatientName)
			if err != nil || got != want {
				t.Fatalf("readVR(explicit, %v) = (%q, %v), want (%q, nil)", bo, got, err, want)
			}
		}
		gotUnknown, err := r.readVR(false, tag.PatientName)
		if err != nil || gotUnknown != "ZZ" {
			t.Fatalf("readVR(explicit unknown, %v) = (%q, %v), want (\"ZZ\", nil)", bo, gotUnknown, err)
		}
	}

	// Verify 0 allocations for known explicit VR.
	uiBytes := []byte("UI")
	src := bytes.NewReader(uiBytes)
	b2 := bufio.NewReader(src)
	r2 := &reader{rawReader: dicomio.NewReader(b2, binary.LittleEndian, dicomio.LimitReadUntilEOF)}
	allocs := testing.AllocsPerRun(100, func() {
		src.Reset(uiBytes)
		b2.Reset(src)
		_, _ = r2.readVR(false, tag.SOPClassUID)
	})
	if allocs != 0 {
		t.Errorf("readVR(explicit UI) allocated %.1f times, want 0", allocs)
	}

	// Implicit VR checks including PixelData -> OW, GenericGroupLength -> UL, and private miss -> UN (0 allocs).
	r := &reader{rawReader: dicomio.NewReader(bufio.NewReader(bytes.NewReader(nil)), binary.LittleEndian, 0)}
	if got, err := r.readVR(true, tag.PixelData); err != nil || got != "OW" {
		t.Errorf("readVR(implicit PixelData) = (%q, %v), want OW", got, err)
	}
	if got, err := r.readVR(true, tag.OverlayData); err != nil || got != "OW" {
		t.Errorf("readVR(implicit OverlayData) = (%q, %v), want OW", got, err)
	}
	if got, err := r.readVR(true, tag.Tag{Group: 0x0010, Element: 0x0000}); err != nil || got != "UL" {
		t.Errorf("readVR(implicit GenericGroupLength) = (%q, %v), want UL", got, err)
	}
	privateTag := tag.Tag{Group: 0x0011, Element: 0x1001}
	if got, err := r.readVR(true, privateTag); err != nil || got != tag.UnknownVR {
		t.Errorf("readVR(implicit private) = (%q, %v), want %q", got, err, tag.UnknownVR)
	}
	implicitMissAllocs := testing.AllocsPerRun(100, func() {
		_, _ = r.readVR(true, privateTag)
	})
	if implicitMissAllocs != 0 {
		t.Errorf("readVR(implicit private miss) allocated %.1f times, want 0", implicitMissAllocs)
	}
}

type partialErrReader struct {
	data  []byte
	err   error
	reads int
}

func (p *partialErrReader) Read(dst []byte) (int, error) {
	p.reads++
	if p.reads == 1 {
		n := copy(dst, p.data)
		return n, p.err
	}
	return 0, io.EOF
}

func TestReadTag_PreservesPartialReadError(t *testing.T) {
	errCustom := errors.New("custom underlying read error")
	pr := &partialErrReader{
		data: []byte{0x10, 0x00},
		err:  errCustom,
	}
	r := &reader{
		rawReader: dicomio.NewReader(bufio.NewReader(pr), binary.LittleEndian, dicomio.LimitReadUntilEOF),
	}
	_, err := r.readTag()
	if !errors.Is(err, errCustom) {
		t.Fatalf("readTag() error = %v, want %v", err, errCustom)
	}
	if pr.reads != 1 {
		t.Fatalf("underlying reader Read() called %d times, want 1", pr.reads)
	}
}

func TestReadString_EdgeCases(t *testing.T) {
	cases := []struct {
		name    string
		input   string
		vl      uint32
		want    []string
		wantErr error
	}{
		{
			name:  "empty",
			input: "",
			want:  []string{""},
		},
		{
			name:  "only_spaces_preserved",
			input: "    ",
			want:  []string{"    "},
		},
		{
			name:  "only_ascii_whitespace_preserved",
			input: " \t\n\r ",
			want:  []string{" \t\n\r "},
		},
		{
			name:  "only_unicode_nbsp_preserved",
			input: " \u00a0 ",
			want:  []string{" \u00a0 "},
		},
		{
			name:  "only_nul_trimmed",
			input: "\x00\x00",
			want:  []string{""},
		},
		{
			name:  "vm1_trimmed_space_and_nul",
			input: " 1.2.840.10008.1.2.1\x00",
			want:  []string{"1.2.840.10008.1.2.1"},
		},
		{
			name:  "vm_multi_split",
			input: " ORIGINAL\\PRIMARY\\AXIAL ",
			want:  []string{"ORIGINAL", "PRIMARY", "AXIAL"},
		},
		{
			name:  "unicode_text_trimmed",
			input: " \u00a0Müller\x00 ",
			want:  []string{"\u00a0Müller"},
		},
		{
			name:    "undefined_length_error",
			vl:      tag.VLUndefinedLength,
			wantErr: ErrorExpectedDefinedLength,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			vl := tc.vl
			if vl == 0 && tc.wantErr == nil {
				vl = uint32(len(tc.input))
			}
			r := &reader{
				rawReader: dicomio.NewReader(bufio.NewReader(strings.NewReader(tc.input)), binary.LittleEndian, int64(len(tc.input))),
			}
			got, err := r.readString(tag.PatientName, vrraw.LongString, vl)
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("readString error = %v, want %v", err, tc.wantErr)
			}
			if tc.wantErr != nil {
				return
			}
			gotStrs := MustGetStrings(got)
			if diff := cmp.Diff(tc.want, gotStrs); diff != "" {
				t.Errorf("readString mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

func TestReadFloat_EdgeCasesAndRounding(t *testing.T) {
	t.Run("float32_special_and_rounding", func(t *testing.T) {
		inputs := []float32{
			20.1001,
			32.22,
			0,
			float32(math.Copysign(0, -1)),
			-123.456,
			math.MaxFloat32,
			math.SmallestNonzeroFloat32,
			float32(math.Inf(1)),
			float32(math.Inf(-1)),
			float32(math.NaN()),
		}
		for _, bo := range []binary.ByteOrder{binary.LittleEndian, binary.BigEndian} {
			var buf bytes.Buffer
			for _, f := range inputs {
				_ = binary.Write(&buf, bo, f)
			}
			r := &reader{
				rawReader: dicomio.NewReader(bufio.NewReader(&buf), bo, int64(buf.Len())),
			}
			val, err := r.readFloat(tag.Tag{}, vrraw.FloatingPointSingle, uint32(buf.Len()))
			if err != nil {
				t.Fatalf("readFloat(FL) error: %v", err)
			}
			got := MustGetFloats(val)
			if len(got) != len(inputs) {
				t.Fatalf("len = %d, want %d", len(got), len(inputs))
			}
			if got[0] != 20.1001 || got[1] != 32.22 {
				t.Errorf("rounding mismatch: got[0]=%v, got[1]=%v", got[0], got[1])
			}
			if !math.Signbit(got[3]) || got[3] != 0 {
				t.Errorf("got[3] = %v, want -0", got[3])
			}
			if !math.IsInf(got[7], 1) || !math.IsInf(got[8], -1) || !math.IsNaN(got[9]) {
				t.Errorf("special float values mismatch: +Inf=%v -Inf=%v NaN=%v", got[7], got[8], got[9])
			}
		}
	})

	t.Run("zero_vl_and_truncated", func(t *testing.T) {
		r := &reader{
			rawReader: dicomio.NewReader(bufio.NewReader(bytes.NewReader(nil)), binary.LittleEndian, 0),
		}
		val, err := r.readFloat(tag.Tag{}, vrraw.FloatingPointSingle, 0)
		if err != nil {
			t.Fatalf("readFloat(vl=0) error: %v", err)
		}
		if len(MustGetFloats(val)) != 0 {
			t.Errorf("expected empty slice for vl=0")
		}

		// Non-multiple VL (2 bytes for FL) should return ErrUnexpectedEOF.
		r2 := &reader{
			rawReader: dicomio.NewReader(bufio.NewReader(bytes.NewReader([]byte{1, 2})), binary.LittleEndian, 2),
		}
		if _, err := r2.readFloat(tag.Tag{}, vrraw.FloatingPointSingle, 2); !errors.Is(err, io.ErrUnexpectedEOF) {
			t.Errorf("readFloat(FL, vl=2) = %v, want io.ErrUnexpectedEOF", err)
		}
	})
}

func TestReadInt_AllVRsAndEdgeCases(t *testing.T) {
	for _, bo := range []binary.ByteOrder{binary.LittleEndian, binary.BigEndian} {
		// US / AT
		var buf bytes.Buffer
		_ = binary.Write(&buf, bo, uint16(100))
		_ = binary.Write(&buf, bo, uint16(65535))
		r := &reader{rawReader: dicomio.NewReader(bufio.NewReader(bytes.NewReader(buf.Bytes())), bo, int64(buf.Len()))}
		val, err := r.readInt(tag.Rows, vrraw.UnsignedShort, uint32(buf.Len()))
		if err != nil || !cmp.Equal(MustGetInts(val), []int{100, 65535}) {
			t.Errorf("US got (%v, %v), want [100 65535]", val, err)
		}

		// SS
		buf.Reset()
		_ = binary.Write(&buf, bo, int16(-32768))
		_ = binary.Write(&buf, bo, int16(42))
		r = &reader{rawReader: dicomio.NewReader(bufio.NewReader(bytes.NewReader(buf.Bytes())), bo, int64(buf.Len()))}
		val, err = r.readInt(tag.Tag{}, vrraw.SignedShort, uint32(buf.Len()))
		if err != nil || !cmp.Equal(MustGetInts(val), []int{-32768, 42}) {
			t.Errorf("SS got (%v, %v), want [-32768 42]", val, err)
		}

		// UL
		buf.Reset()
		_ = binary.Write(&buf, bo, uint32(123456))
		r = &reader{rawReader: dicomio.NewReader(bufio.NewReader(bytes.NewReader(buf.Bytes())), bo, int64(buf.Len()))}
		val, err = r.readInt(tag.Tag{}, vrraw.UnsignedLong, uint32(buf.Len()))
		if err != nil || !cmp.Equal(MustGetInts(val), []int{123456}) {
			t.Errorf("UL got (%v, %v), want [123456]", val, err)
		}

		// SL
		buf.Reset()
		_ = binary.Write(&buf, bo, int32(-987654))
		r = &reader{rawReader: dicomio.NewReader(bufio.NewReader(bytes.NewReader(buf.Bytes())), bo, int64(buf.Len()))}
		val, err = r.readInt(tag.Tag{}, vrraw.SignedLong, uint32(buf.Len()))
		if err != nil || !cmp.Equal(MustGetInts(val), []int{-987654}) {
			t.Errorf("SL got (%v, %v), want [-987654]", val, err)
		}
	}

	// Zero VL & unknown VR & non-multiple VL.
	rZero := &reader{rawReader: dicomio.NewReader(bufio.NewReader(bytes.NewReader(nil)), binary.LittleEndian, 0)}
	val, err := rZero.readInt(tag.Rows, vrraw.UnsignedShort, 0)
	if err != nil || len(MustGetInts(val)) != 0 {
		t.Errorf("readInt(vl=0) = (%v, %v), want empty", val, err)
	}
	rBadVR := &reader{rawReader: dicomio.NewReader(bufio.NewReader(bytes.NewReader([]byte{1, 2})), binary.LittleEndian, 2)}
	if _, err := rBadVR.readInt(tag.Rows, "XX", 2); err == nil {
		t.Errorf("readInt(unknown VR) expected error, got nil")
	}
	rOdd := &reader{rawReader: dicomio.NewReader(bufio.NewReader(bytes.NewReader([]byte{1, 2, 3})), binary.LittleEndian, 3)}
	if _, err := rOdd.readInt(tag.Rows, vrraw.UnsignedShort, 3); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Errorf("readInt(US, vl=3) = %v, want io.ErrUnexpectedEOF", err)
	}
}

func TestReadSequenceItem_DefinedAndUndefined(t *testing.T) {
	// Build one explicit-VR little-endian PatientName element: (0010,0010) PN VL=4 "DOE "
	elemBytes := []byte{
		0x10, 0x00, 0x10, 0x00, // tag (0010,0010)
		'P', 'N', // VR
		0x04, 0x00, // VL = 4
		'D', 'O', 'E', ' ',
	}

	t.Run("defined_length", func(t *testing.T) {
		raw := dicomio.NewReader(bufio.NewReader(bytes.NewReader(elemBytes)), binary.LittleEndian, int64(len(elemBytes)))
		r := &reader{rawReader: raw}
		val, err := r.readSequenceItem(tag.Item, "NA", uint32(len(elemBytes)), nil)
		if err != nil {
			t.Fatalf("readSequenceItem(defined) error: %v", err)
		}
		item := val.(*SequenceItemValue)
		if len(item.elements) != 1 || item.elements[0].Tag != tag.PatientName {
			t.Fatalf("unexpected item elements: %+v", item.elements)
		}
		if got := MustGetStrings(item.elements[0].Value); !cmp.Equal(got, []string{"DOE"}) {
			t.Errorf("got %v, want [DOE]", got)
		}
	})

	t.Run("undefined_length", func(t *testing.T) {
		delim := []byte{
			0xfe, 0xff, 0x0d, 0xe0, // ItemDelimitationItem (fffe,e00d)
			0x00, 0x00, 0x00, 0x00, // VL = 0 (implicit)
		}
		payload := append(append([]byte{}, elemBytes...), delim...)
		raw := dicomio.NewReader(bufio.NewReader(bytes.NewReader(payload)), binary.LittleEndian, int64(len(payload)))
		r := &reader{rawReader: raw}
		val, err := r.readSequenceItem(tag.Item, "NA", tag.VLUndefinedLength, nil)
		if err != nil {
			t.Fatalf("readSequenceItem(undefined) error: %v", err)
		}
		item := val.(*SequenceItemValue)
		if len(item.elements) != 1 || item.elements[0].Tag != tag.PatientName {
			t.Fatalf("unexpected item elements: %+v", item.elements)
		}
	})

	t.Run("empty_defined_length", func(t *testing.T) {
		raw := dicomio.NewReader(bufio.NewReader(bytes.NewReader(nil)), binary.LittleEndian, 0)
		r := &reader{rawReader: raw}
		val, err := r.readSequenceItem(tag.Item, "NA", 0, nil)
		if err != nil {
			t.Fatalf("readSequenceItem(empty) error: %v", err)
		}
		item := val.(*SequenceItemValue)
		if len(item.elements) != 0 {
			t.Fatalf("expected 0 elements, got %d", len(item.elements))
		}
	})
}

func BenchmarkReadFloat_FL1000(b *testing.B) {
	var buf bytes.Buffer
	for i := 0; i < 1000; i++ {
		_ = binary.Write(&buf, binary.LittleEndian, float32(i)*0.125+20.1001)
	}
	raw := buf.Bytes()
	br := bytes.NewReader(raw)
	bufioR := bufio.NewReader(br)
	r := &reader{rawReader: dicomio.NewReader(bufioR, binary.LittleEndian, dicomio.LimitReadUntilEOF)}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		br.Reset(raw)
		bufioR.Reset(br)
		if _, err := r.readFloat(tag.Tag{}, vrraw.FloatingPointSingle, uint32(len(raw))); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkReadString_LongDS(b *testing.B) {
	raw := []byte(strings.Repeat("1.23456\\", 511) + "1.23456 ")
	br := bytes.NewReader(raw)
	bufioR := bufio.NewReader(br)
	r := &reader{rawReader: dicomio.NewReader(bufioR, binary.LittleEndian, dicomio.LimitReadUntilEOF)}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		br.Reset(raw)
		bufioR.Reset(br)
		if _, err := r.readString(tag.Tag{}, vrraw.DecimalString, uint32(len(raw))); err != nil {
			b.Fatal(err)
		}
	}
}
