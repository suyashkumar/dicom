package dicomio

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"math"
	"testing"
)

type failingWriter struct {
	failAfter int
	writes    int
	err       error
}

func (f *failingWriter) Write(p []byte) (int, error) {
	if f.writes >= f.failAfter {
		return 0, f.err
	}
	f.writes++
	return len(p), nil
}

func TestWriterScalars(t *testing.T) {
	orders := []struct {
		name string
		bo   binary.ByteOrder
	}{
		{name: "LittleEndian", bo: binary.LittleEndian},
		{name: "BigEndian", bo: binary.BigEndian},
	}

	for _, ord := range orders {
		t.Run(ord.name, func(t *testing.T) {
			var got bytes.Buffer
			w := NewWriter(&got, ord.bo, false)

			var want bytes.Buffer
			writeWant := func(v any) {
				t.Helper()
				if err := binary.Write(&want, ord.bo, v); err != nil {
					t.Fatalf("binary.Write failed: %v", err)
				}
			}

			if err := w.WriteByte(0xAB); err != nil {
				t.Fatalf("WriteByte failed: %v", err)
			}
			writeWant(byte(0xAB))

			for _, v := range []uint16{0, 1, 0x1234, math.MaxUint16} {
				if err := w.WriteUInt16(v); err != nil {
					t.Fatalf("WriteUInt16(%d) failed: %v", v, err)
				}
				writeWant(v)
			}

			for _, v := range []uint32{0, 1, 0x12345678, math.MaxUint32} {
				if err := w.WriteUInt32(v); err != nil {
					t.Fatalf("WriteUInt32(%d) failed: %v", v, err)
				}
				writeWant(v)
			}

			for _, v := range []float32{0, float32(math.Copysign(0, -1)), -123.456, float32(math.Inf(1)), float32(math.Inf(-1)), float32(math.NaN())} {
				if err := w.WriteFloat32(v); err != nil {
					t.Fatalf("WriteFloat32(%v) failed: %v", v, err)
				}
				writeWant(v)
			}

			for _, v := range []float64{0, math.Copysign(0, -1), 20.1019, -98765.4321, math.Inf(1), math.Inf(-1), math.NaN()} {
				if err := w.WriteFloat64(v); err != nil {
					t.Fatalf("WriteFloat64(%v) failed: %v", v, err)
				}
				writeWant(v)
			}

			if !bytes.Equal(got.Bytes(), want.Bytes()) {
				t.Fatalf("output mismatch:\ngot:  %x\nwant: %x", got.Bytes(), want.Bytes())
			}
		})
	}
}

func TestWriterWriteByteNilByteOrder(t *testing.T) {
	var buf bytes.Buffer
	w := NewWriter(&buf, nil, false)
	if err := w.WriteByte(0x42); err != nil {
		t.Fatalf("WriteByte with nil ByteOrder returned error: %v", err)
	}
	if !bytes.Equal(buf.Bytes(), []byte{0x42}) {
		t.Fatalf("got %x, want 42", buf.Bytes())
	}
}

func TestWriterWriteZeros(t *testing.T) {
	for _, n := range []int{0, 1, 2, 127, 128, 129, 256, 300} {
		var buf bytes.Buffer
		w := NewWriter(&buf, binary.LittleEndian, false)
		if err := w.WriteZeros(n); err != nil {
			t.Fatalf("WriteZeros(%d) returned error: %v", n, err)
		}
		if buf.Len() != n {
			t.Fatalf("WriteZeros(%d) wrote %d bytes", n, buf.Len())
		}
		for i, b := range buf.Bytes() {
			if b != 0 {
				t.Fatalf("WriteZeros(%d) non-zero byte at %d: %x", n, i, b)
			}
		}
	}
}

func TestWriterWriteStringAndBytes(t *testing.T) {
	var buf bytes.Buffer
	w := NewWriter(&buf, binary.LittleEndian, false)

	if err := w.WriteString("DICM"); err != nil {
		t.Fatalf("WriteString failed: %v", err)
	}
	if err := w.WriteBytes([]byte{0x01, 0x02, 0x03}); err != nil {
		t.Fatalf("WriteBytes failed: %v", err)
	}
	want := []byte{'D', 'I', 'C', 'M', 0x01, 0x02, 0x03}
	if !bytes.Equal(buf.Bytes(), want) {
		t.Fatalf("got %x, want %x", buf.Bytes(), want)
	}
}

func TestWriterErrorPropagation(t *testing.T) {
	sentinel := errors.New("write boom")
	tests := []struct {
		name string
		fn   func(*Writer) error
	}{
		{"WriteByte", func(w *Writer) error { return w.WriteByte(1) }},
		{"WriteBytes", func(w *Writer) error { return w.WriteBytes([]byte{1, 2}) }},
		{"WriteString", func(w *Writer) error { return w.WriteString("OB") }},
		{"WriteZeros_small", func(w *Writer) error { return w.WriteZeros(2) }},
		{"WriteZeros_multiChunk", func(w *Writer) error { return w.WriteZeros(300) }},
		{"WriteUInt16", func(w *Writer) error { return w.WriteUInt16(1) }},
		{"WriteUInt32", func(w *Writer) error { return w.WriteUInt32(1) }},
		{"WriteFloat32", func(w *Writer) error { return w.WriteFloat32(1.5) }},
		{"WriteFloat64", func(w *Writer) error { return w.WriteFloat64(1.5) }},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			fw := &failingWriter{failAfter: 0, err: sentinel}
			w := NewWriter(fw, binary.LittleEndian, false)
			if err := tc.fn(w); !errors.Is(err, sentinel) {
				t.Fatalf("got err %v, want %v", err, sentinel)
			}
		})
	}

	t.Run("WriteZeros_secondChunkFails", func(t *testing.T) {
		fw := &failingWriter{failAfter: 1, err: sentinel}
		w := NewWriter(fw, binary.LittleEndian, false)
		if err := w.WriteZeros(200); !errors.Is(err, sentinel) {
			t.Fatalf("got err %v, want %v", err, sentinel)
		}
	})
}

func TestWriterZeroAllocs(t *testing.T) {
	bw := bufio.NewWriterSize(io.Discard, 4096)
	w := NewWriter(bw, binary.LittleEndian, false)

	checkZeroAllocs := func(name string, fn func()) {
		t.Helper()
		allocs := testing.AllocsPerRun(100, fn)
		if allocs != 0 {
			t.Errorf("%s allocated %.1f times/op, want 0", name, allocs)
		}
	}

	checkZeroAllocs("WriteByte", func() { _ = w.WriteByte(0x01) })
	checkZeroAllocs("WriteUInt16", func() { _ = w.WriteUInt16(0x1234) })
	checkZeroAllocs("WriteUInt32", func() { _ = w.WriteUInt32(0x12345678) })
	checkZeroAllocs("WriteFloat32", func() { _ = w.WriteFloat32(3.14) })
	checkZeroAllocs("WriteFloat64", func() { _ = w.WriteFloat64(3.14159) })
	checkZeroAllocs("WriteZeros(2)", func() { _ = w.WriteZeros(2) })
	checkZeroAllocs("WriteZeros(128)", func() { _ = w.WriteZeros(128) })
	checkZeroAllocs("WriteString", func() { _ = w.WriteString("OB") })
}
