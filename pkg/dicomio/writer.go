package dicomio

import (
	"encoding/binary"
	"io"
	"math"
)

// zeroBuf is a read-only zero buffer used by WriteZeros to avoid heap allocations.
var zeroBuf [128]byte

// Writer is a lower level encoder that manages writing out entities to an
// io.Reader.
type Writer struct {
	out      io.Writer
	bo       binary.ByteOrder
	implicit bool
	scratch  [8]byte
}

// NewWriter initializes and returns a Writer.
func NewWriter(out io.Writer, bo binary.ByteOrder, implicit bool) *Writer {
	return &Writer{
		out:      out,
		bo:       bo,
		implicit: implicit,
	}
}

// SetTransferSyntax sets the current transfer syntax of this Writer.
func (w *Writer) SetTransferSyntax(bo binary.ByteOrder, implicit bool) {
	w.bo = bo
	w.implicit = implicit
}

// GetTransferSyntax gets the current transfer syntax of this Writer.
func (w *Writer) GetTransferSyntax() (binary.ByteOrder, bool) {
	return w.bo, w.implicit
}

// WriteZeros writes n bytes of zeros at the current position of the Writer.
func (w *Writer) WriteZeros(n int) error {
	for n > 0 {
		chunk := n
		if chunk > len(zeroBuf) {
			chunk = len(zeroBuf)
		}
		if _, err := w.out.Write(zeroBuf[:chunk]); err != nil {
			return err
		}
		n -= chunk
	}
	return nil
}

// WriteString writes the provided string to the Writer.
func (w *Writer) WriteString(v string) error {
	_, err := io.WriteString(w.out, v)
	return err
}

// WriteByte writes the provided byte to the Writer.
func (w *Writer) WriteByte(v byte) error {
	w.scratch[0] = v
	_, err := w.out.Write(w.scratch[:1])
	return err
}

// WriteBytes writes the provided byte slice to the Writer.
func (w *Writer) WriteBytes(v []byte) error {
	_, err := w.out.Write(v)
	return err
}

// WriteUInt16 writes the provided uint16 to the Writer.
func (w *Writer) WriteUInt16(v uint16) error {
	w.bo.PutUint16(w.scratch[:2], v)
	_, err := w.out.Write(w.scratch[:2])
	return err
}

// WriteUInt32 writes the provided uint32 to the Writer.
func (w *Writer) WriteUInt32(v uint32) error {
	w.bo.PutUint32(w.scratch[:4], v)
	_, err := w.out.Write(w.scratch[:4])
	return err
}

// WriteFloat32 writes the provided float32 to the Writer.
func (w *Writer) WriteFloat32(v float32) error {
	w.bo.PutUint32(w.scratch[:4], math.Float32bits(v))
	_, err := w.out.Write(w.scratch[:4])
	return err
}

// WriteFloat64 writes the provided float64 to the Writer.
func (w *Writer) WriteFloat64(v float64) error {
	w.bo.PutUint64(w.scratch[:8], math.Float64bits(v))
	_, err := w.out.Write(w.scratch[:8])
	return err
}
