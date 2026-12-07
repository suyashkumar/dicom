package dicomio

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"math"
	"strings"
	"testing"

	"github.com/suyashkumar/dicom/pkg/charset"
)

// oneByteReader yields at most 1 byte per Read call to exercise partial-read
// and buffer-boundary paths.
type oneByteReader struct {
	data []byte
	pos  int
}

func (o *oneByteReader) Read(p []byte) (int, error) {
	if o.pos >= len(o.data) {
		return 0, io.EOF
	}
	if len(p) == 0 {
		return 0, nil
	}
	p[0] = o.data[o.pos]
	o.pos++
	return 1, nil
}

func TestReader_Scalars(t *testing.T) {
	for _, bo := range []binary.ByteOrder{binary.LittleEndian, binary.BigEndian} {
		name := "LE"
		if bo == binary.BigEndian {
			name = "BE"
		}
		for _, mode := range []string{"buffered", "onebyte"} {
			t.Run(name+"_"+mode, func(t *testing.T) {
				var buf bytes.Buffer
				wantU8 := uint8(0xAB)
				wantU16 := uint16(0x1234)
				wantU32 := uint32(0x12345678)
				wantI16 := int16(-12345)
				wantI32 := int32(-123456789)
				wantF32 := float32(3.1415927)
				wantF64 := float64(-98765.4321098765)

				_ = binary.Write(&buf, bo, wantU8)
				_ = binary.Write(&buf, bo, wantU16)
				_ = binary.Write(&buf, bo, wantU32)
				_ = binary.Write(&buf, bo, wantI16)
				_ = binary.Write(&buf, bo, wantI32)
				_ = binary.Write(&buf, bo, wantF32)
				_ = binary.Write(&buf, bo, wantF64)

				raw := buf.Bytes()
				var br *bufio.Reader
				if mode == "buffered" {
					br = bufio.NewReader(bytes.NewReader(raw))
					_, _ = br.Peek(1) // prime buffer
				} else {
					br = bufio.NewReaderSize(&oneByteReader{data: raw}, 16)
				}

				r := NewReader(br, bo, int64(len(raw)))

				u8, err := r.ReadUInt8()
				if err != nil || u8 != wantU8 {
					t.Fatalf("ReadUInt8 = (%#x, %v), want (%#x, nil)", u8, err, wantU8)
				}
				u16, err := r.ReadUInt16()
				if err != nil || u16 != wantU16 {
					t.Fatalf("ReadUInt16 = (%#x, %v), want (%#x, nil)", u16, err, wantU16)
				}
				u32, err := r.ReadUInt32()
				if err != nil || u32 != wantU32 {
					t.Fatalf("ReadUInt32 = (%#x, %v), want (%#x, nil)", u32, err, wantU32)
				}
				i16, err := r.ReadInt16()
				if err != nil || i16 != wantI16 {
					t.Fatalf("ReadInt16 = (%d, %v), want (%d, nil)", i16, err, wantI16)
				}
				i32, err := r.ReadInt32()
				if err != nil || i32 != wantI32 {
					t.Fatalf("ReadInt32 = (%d, %v), want (%d, nil)", i32, err, wantI32)
				}
				f32, err := r.ReadFloat32()
				if err != nil || math.Float32bits(f32) != math.Float32bits(wantF32) {
					t.Fatalf("ReadFloat32 = (%v, %v), want (%v, nil)", f32, err, wantF32)
				}
				f64, err := r.ReadFloat64()
				if err != nil || math.Float64bits(f64) != math.Float64bits(wantF64) {
					t.Fatalf("ReadFloat64 = (%v, %v), want (%v, nil)", f64, err, wantF64)
				}
				if r.BytesLeftUntilLimit() != 0 {
					t.Errorf("BytesLeftUntilLimit = %d, want 0", r.BytesLeftUntilLimit())
				}
			})
		}
	}
}

func TestReader_ScalarEOFAndLimitSemantics(t *testing.T) {
	t.Run("EOF_at_zero_bytes", func(t *testing.T) {
		r := NewReader(bufio.NewReader(bytes.NewReader(nil)), binary.LittleEndian, LimitReadUntilEOF)
		if _, err := r.ReadUInt8(); !errors.Is(err, io.EOF) {
			t.Errorf("ReadUInt8 = %v, want io.EOF", err)
		}
		if _, err := r.ReadUInt16(); !errors.Is(err, io.EOF) {
			t.Errorf("ReadUInt16 = %v, want io.EOF", err)
		}
		if _, err := r.ReadUInt32(); !errors.Is(err, io.EOF) {
			t.Errorf("ReadUInt32 = %v, want io.EOF", err)
		}
		if _, err := r.ReadFloat64(); !errors.Is(err, io.EOF) {
			t.Errorf("ReadFloat64 = %v, want io.EOF", err)
		}
	})

	t.Run("EOF_at_limit_zero", func(t *testing.T) {
		r := NewReader(bufio.NewReader(bytes.NewReader([]byte{1, 2, 3, 4, 5, 6, 7, 8})), binary.LittleEndian, 0)
		if _, err := r.ReadUInt8(); !errors.Is(err, io.EOF) {
			t.Errorf("ReadUInt8 = %v, want io.EOF", err)
		}
		if _, err := r.ReadUInt16(); !errors.Is(err, io.EOF) {
			t.Errorf("ReadUInt16 = %v, want io.EOF", err)
		}
		if _, err := r.ReadUInt32(); !errors.Is(err, io.EOF) {
			t.Errorf("ReadUInt32 = %v, want io.EOF", err)
		}
		if _, err := r.ReadFloat64(); !errors.Is(err, io.EOF) {
			t.Errorf("ReadFloat64 = %v, want io.EOF", err)
		}
	})

	t.Run("ErrUnexpectedEOF_on_partial_underlying", func(t *testing.T) {
		r := NewReader(bufio.NewReader(bytes.NewReader([]byte{0x01})), binary.LittleEndian, LimitReadUntilEOF)
		if _, err := r.ReadUInt16(); !errors.Is(err, io.ErrUnexpectedEOF) {
			t.Errorf("ReadUInt16 on 1 byte = %v, want io.ErrUnexpectedEOF", err)
		}
		r = NewReader(bufio.NewReader(bytes.NewReader([]byte{1, 2, 3})), binary.LittleEndian, LimitReadUntilEOF)
		if _, err := r.ReadUInt32(); !errors.Is(err, io.ErrUnexpectedEOF) {
			t.Errorf("ReadUInt32 on 3 bytes = %v, want io.ErrUnexpectedEOF", err)
		}
		r = NewReader(bufio.NewReader(bytes.NewReader([]byte{1, 2, 3, 4, 5})), binary.LittleEndian, LimitReadUntilEOF)
		if _, err := r.ReadFloat64(); !errors.Is(err, io.ErrUnexpectedEOF) {
			t.Errorf("ReadFloat64 on 5 bytes = %v, want io.ErrUnexpectedEOF", err)
		}
	})

	t.Run("ErrUnexpectedEOF_on_partial_limit", func(t *testing.T) {
		data := []byte{1, 2, 3, 4, 5, 6, 7, 8}
		r := NewReader(bufio.NewReader(bytes.NewReader(data)), binary.LittleEndian, 1)
		if _, err := r.ReadUInt16(); !errors.Is(err, io.ErrUnexpectedEOF) {
			t.Errorf("ReadUInt16 with limit 1 = %v, want io.ErrUnexpectedEOF", err)
		}
		if r.BytesLeftUntilLimit() != 0 {
			t.Errorf("BytesLeftUntilLimit = %d, want 0", r.BytesLeftUntilLimit())
		}
		// Next read at limit 0 must return io.EOF.
		if _, err := r.ReadUInt16(); !errors.Is(err, io.EOF) {
			t.Errorf("subsequent ReadUInt16 = %v, want io.EOF", err)
		}

		// Limit > 0 but underlying has 0 bytes -> must return io.EOF (matching io.ReadFull).
		rEmpty := NewReader(bufio.NewReader(bytes.NewReader(nil)), binary.LittleEndian, 1)
		if _, err := rEmpty.ReadUInt16(); !errors.Is(err, io.EOF) {
			t.Errorf("ReadUInt16 with limit 1 on empty reader = %v, want io.EOF", err)
		}
	})
}

func TestReader_Skip(t *testing.T) {
	data := make([]byte, 10000)
	for i := range data {
		data[i] = byte(i % 251)
	}

	r := NewReader(bufio.NewReaderSize(bytes.NewReader(data), 64), binary.LittleEndian, int64(len(data)))
	if err := r.Skip(0); err != nil {
		t.Fatalf("Skip(0) error: %v", err)
	}
	if err := r.Skip(10); err != nil {
		t.Fatalf("Skip(10) error: %v", err)
	}
	if err := r.Skip(5000); err != nil {
		t.Fatalf("Skip(5000) error: %v", err)
	}
	b, err := r.ReadUInt8()
	if err != nil || b != data[5010] {
		t.Fatalf("ReadUInt8 after Skip(5010) = (%d, %v), want (%d, nil)", b, err, data[5010])
	}
	if got := r.BytesLeftUntilLimit(); got != int64(len(data)-5011) {
		t.Fatalf("BytesLeftUntilLimit = %d, want %d", got, len(data)-5011)
	}

	// Skipping past limit returns ErrorInsufficientBytesLeft without advancing.
	if err := r.Skip(int64(len(data))); !errors.Is(err, ErrorInsufficientBytesLeft) {
		t.Fatalf("Skip past limit = %v, want ErrorInsufficientBytesLeft", err)
	}
	if got := r.BytesLeftUntilLimit(); got != int64(len(data)-5011) {
		t.Fatalf("BytesLeftUntilLimit changed on failed Skip: got %d", got)
	}

	// Skipping past underlying EOF with LimitReadUntilEOF returns io.EOF.
	rEOF := NewReader(bufio.NewReader(bytes.NewReader([]byte{1, 2, 3})), binary.LittleEndian, LimitReadUntilEOF)
	if err := rEOF.Skip(5); !errors.Is(err, io.EOF) {
		t.Fatalf("Skip past underlying EOF = %v, want io.EOF", err)
	}
}

func TestReader_ReadStringAndCharsets(t *testing.T) {
	t.Run("empty_at_eof", func(t *testing.T) {
		r := NewReader(bufio.NewReader(bytes.NewReader(nil)), binary.LittleEndian, 0)
		s, err := r.ReadString(0)
		if err != nil || s != "" {
			t.Fatalf("ReadString(0) = (%q, %v), want (\"\", nil)", s, err)
		}
	})

	t.Run("UTF8_buffered_scratch_and_large", func(t *testing.T) {
		small := "Hello, DICOM!"
		medium := strings.Repeat("A", 100)
		large := strings.Repeat("B", 300)
		veryLarge := strings.Repeat("C", maxReadStringPrealloc+128)
		payload := small + medium + large + veryLarge

		// Buffered fast path.
		br := bufio.NewReader(strings.NewReader(payload))
		_, _ = br.Peek(1)
		r := NewReader(br, binary.LittleEndian, int64(len(payload)))
		for _, want := range []string{small, medium, large, veryLarge} {
			got, err := r.ReadString(uint32(len(want)))
			if err != nil || got != want {
				t.Fatalf("buffered ReadString(%d) len=%d err=%v, want len=%d", len(want), len(got), err, len(want))
			}
		}

		// Unbuffered/one-byte path exercising scratch (<=128), heap (<=64KiB), and chunked (>64KiB).
		r2 := NewReader(bufio.NewReaderSize(&oneByteReader{data: []byte(payload)}, 16), binary.LittleEndian, int64(len(payload)))
		for _, want := range []string{small, medium, large, veryLarge} {
			got, err := r2.ReadString(uint32(len(want)))
			if err != nil || got != want {
				t.Fatalf("unbuffered ReadString(%d) len=%d err=%v, want len=%d", len(want), len(got), err, len(want))
			}
		}
	})

	t.Run("ISO_IR_192_invalid_UTF8_replacement", func(t *testing.T) {
		cs, err := charset.ParseSpecificCharacterSet([]string{"ISO_IR 192"})
		if err != nil {
			t.Fatalf("ParseSpecificCharacterSet error: %v", err)
		}
		payload := []byte{'a', 0xff, 'b'}
		br := bufio.NewReader(bytes.NewReader(payload))
		_, _ = br.Peek(1)
		r := NewReader(br, binary.LittleEndian, int64(len(payload)))
		r.SetCodingSystem(cs)

		got, err := r.ReadString(uint32(len(payload)))
		if err != nil || got != "a\ufffdb" {
			t.Fatalf("ISO_IR 192 ReadString = (%q, %v), want %q", got, err, "a\ufffdb")
		}
	})

	t.Run("ISO_IR_100_ASCII_and_Latin1", func(t *testing.T) {
		cs, err := charset.ParseSpecificCharacterSet([]string{"ISO_IR 100"})
		if err != nil {
			t.Fatalf("ParseSpecificCharacterSet error: %v", err)
		}
		asciiStr := "1.2.840.10008.1.2.1"
		latin1Bytes := []byte{'M', 0xfc, 'l', 'l', 'e', 'r'}
		payload := append([]byte(asciiStr), latin1Bytes...)

		br := bufio.NewReader(bytes.NewReader(payload))
		_, _ = br.Peek(1)
		r := NewReader(br, binary.LittleEndian, int64(len(payload)))
		r.SetCodingSystem(cs)

		gotASCII, err := r.ReadString(uint32(len(asciiStr)))
		if err != nil || gotASCII != asciiStr {
			t.Fatalf("ASCII ReadString = (%q, %v), want %q", gotASCII, err, asciiStr)
		}
		gotLatin1, err := r.ReadString(uint32(len(latin1Bytes)))
		if err != nil || gotLatin1 != "Müller" {
			t.Fatalf("Latin-1 ReadString = (%q, %v), want %q", gotLatin1, err, "Müller")
		}
	})

	t.Run("ISO_2022_IR_87_not_bypassed", func(t *testing.T) {
		cs, err := charset.ParseSpecificCharacterSet([]string{"ISO 2022 IR 87"})
		if err != nil {
			t.Fatalf("ParseSpecificCharacterSet error: %v", err)
		}
		// Pure 7-bit bytes containing ISO-2022-JP escape sequence for "山田".
		jpBytes := []byte{0x1b, '$', 'B', ';', '3', 'E', 'D', 0x1b, '(', 'B'}
		br := bufio.NewReader(bytes.NewReader(jpBytes))
		_, _ = br.Peek(1)
		r := NewReader(br, binary.LittleEndian, int64(len(jpBytes)))
		r.SetCodingSystem(cs)

		got, err := r.ReadString(uint32(len(jpBytes)))
		if err != nil || got != "山田" {
			t.Fatalf("ISO 2022 IR 87 ReadString = (%q, %v), want %q", got, err, "山田")
		}
	})

	t.Run("ReadString_limit_and_EOF", func(t *testing.T) {
		r := NewReader(bufio.NewReader(strings.NewReader("abc")), binary.LittleEndian, 2)
		if _, err := r.ReadString(3); !errors.Is(err, io.ErrUnexpectedEOF) {
			t.Errorf("ReadString past limit = %v, want io.ErrUnexpectedEOF", err)
		}
		if _, err := r.ReadString(1); !errors.Is(err, io.EOF) {
			t.Errorf("ReadString at limit = %v, want io.EOF", err)
		}
	})

	t.Run("ReadString_huge_n_no_OOM", func(t *testing.T) {
		const hugeN uint32 = 0x7ffffffe

		// Finite limit > 0 with tiny input must drain without allocating hugeN.
		rFinite := NewReader(bufio.NewReader(strings.NewReader("tiny")), binary.LittleEndian, 4)
		if _, err := rFinite.ReadString(hugeN); !errors.Is(err, io.ErrUnexpectedEOF) {
			t.Errorf("ReadString(hugeN) finite limit = %v, want io.ErrUnexpectedEOF", err)
		}
		if rFinite.BytesLeftUntilLimit() != 0 {
			t.Errorf("BytesLeftUntilLimit = %d, want 0", rFinite.BytesLeftUntilLimit())
		}

		// Finite limit > 0 with empty underlying returns io.EOF.
		rFiniteEmpty := NewReader(bufio.NewReader(strings.NewReader("")), binary.LittleEndian, 4)
		if _, err := rFiniteEmpty.ReadString(hugeN); !errors.Is(err, io.EOF) {
			t.Errorf("ReadString(hugeN) finite limit empty = %v, want io.EOF", err)
		}

		// LimitReadUntilEOF with tiny input must not allocate hugeN.
		rUnlim := NewReader(bufio.NewReader(strings.NewReader("tiny")), binary.LittleEndian, LimitReadUntilEOF)
		if _, err := rUnlim.ReadString(hugeN); !errors.Is(err, io.ErrUnexpectedEOF) {
			t.Errorf("ReadString(hugeN) unlimited = %v, want io.ErrUnexpectedEOF", err)
		}

		// LimitReadUntilEOF with empty input returns io.EOF.
		rUnlimEmpty := NewReader(bufio.NewReader(strings.NewReader("")), binary.LittleEndian, LimitReadUntilEOF)
		if _, err := rUnlimEmpty.ReadString(hugeN); !errors.Is(err, io.EOF) {
			t.Errorf("ReadString(hugeN) unlimited empty = %v, want io.EOF", err)
		}
	})
}

func BenchmarkReader_ReadUInt16(b *testing.B) {
	data := make([]byte, 4096)
	br := bytes.NewReader(data)
	buf := bufio.NewReader(br)
	r := NewReader(buf, binary.LittleEndian, LimitReadUntilEOF)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if i%2048 == 0 {
			br.Reset(data)
			buf.Reset(br)
			r.bytesRead = 0
		}
		if _, err := r.ReadUInt16(); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkReader_Skip2(b *testing.B) {
	data := make([]byte, 4096)
	br := bytes.NewReader(data)
	buf := bufio.NewReader(br)
	r := NewReader(buf, binary.LittleEndian, LimitReadUntilEOF)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if i%2048 == 0 {
			br.Reset(data)
			buf.Reset(br)
			r.bytesRead = 0
		}
		if err := r.Skip(2); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkReader_ReadString(b *testing.B) {
	sample := []byte(strings.Repeat("1.2.840.10008.1.2.1 ", 200))
	for _, tc := range []struct {
		name    string
		charset string
	}{
		{"UTF8_ISO_IR_192", "ISO_IR 192"},
		{"ASCII_ISO_IR_100", "ISO_IR 100"},
	} {
		b.Run(tc.name, func(b *testing.B) {
			cs, err := charset.ParseSpecificCharacterSet([]string{tc.charset})
			if err != nil {
				b.Fatal(err)
			}
			br := bytes.NewReader(sample)
			buf := bufio.NewReader(br)
			r := NewReader(buf, binary.LittleEndian, LimitReadUntilEOF)
			r.SetCodingSystem(cs)
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				if i%200 == 0 {
					br.Reset(sample)
					buf.Reset(br)
					r.bytesRead = 0
				}
				if _, err := r.ReadString(20); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
