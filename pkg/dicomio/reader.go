package dicomio

import (
	"bufio"
	"bytes"
	"compress/flate"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"

	"github.com/suyashkumar/dicom/pkg/charset"
)

var (
	// ErrorInsufficientBytesLeft indicates there are not enough bytes left in
	// the current buffer (or enough bytes left until the currently set limit)
	// to complete the operation.
	ErrorInsufficientBytesLeft = errors.New("not enough bytes left until buffer limit to complete this operation")
)

// LimitReadUntilEOF is a special dicomio.Reader limit indicating that there is no hard limit and the
// Reader should read until EOF.
const LimitReadUntilEOF = -9999

// maxReadStringPrealloc caps the upfront slice allocation in ReadString so
// malformed huge lengths under LimitReadUntilEOF cannot OOM or panic on 32-bit.
const maxReadStringPrealloc = 64 * 1024

type Reader struct {
	in         *bufio.Reader
	bo         binary.ByteOrder
	implicit   bool
	limit      int64
	bytesRead  int64
	limitStack []int64
	// cs represents the CodingSystem to use when reading the string. If a
	// particular encoding.Decoder within this CodingSystem is nil, assume
	// UTF-8.
	cs      charset.CodingSystem
	scratch [128]byte
}

// NewReader creates and returns a new *dicomio.Reader.
func NewReader(in *bufio.Reader, bo binary.ByteOrder, limit int64) *Reader {
	return &Reader{
		in:        in,
		bo:        bo,
		limit:     limit,
		bytesRead: 0,
	}
}

func (r *Reader) BytesLeftUntilLimit() int64 {
	if r.limit == LimitReadUntilEOF {
		return math.MaxInt64
	}
	return r.limit - r.bytesRead
}

func (r *Reader) Read(p []byte) (int, error) {
	left := r.BytesLeftUntilLimit()
	// Check if we've hit the limit
	if left <= 0 {
		if len(p) == 0 {
			return 0, nil
		}
		return 0, io.EOF
	}

	// If asking for more than we have left, just return whatever we've got left
	// TODO: return a special kind of error if this situation occurs to inform the caller
	if int64(len(p)) > left {
		p = p[:left]
	}
	n, err := r.in.Read(p)
	if n >= 0 {
		r.bytesRead += int64(n)
	}
	return n, err
}

// readExact reads exactly len(p) bytes from r.in respecting r.limit, matching
// io.ReadFull(r, p) EOF vs ErrUnexpectedEOF semantics.
func (r *Reader) readExact(p []byte) error {
	if len(p) == 0 {
		return nil
	}
	left := r.BytesLeftUntilLimit()
	if left <= 0 {
		return io.EOF
	}
	if int64(len(p)) <= left {
		n, err := io.ReadFull(r.in, p)
		r.bytesRead += int64(n)
		return err
	}
	n, err := io.ReadFull(r.in, p[:left])
	r.bytesRead += int64(n)
	if err != nil {
		return err
	}
	return io.ErrUnexpectedEOF
}

// readN returns exactly n bytes (n <= len(r.scratch)) using the buffered Peek
// fast path when available and falling back to readExact into r.scratch.
// The returned slice is only valid until the next read on r.
func (r *Reader) readN(n int) ([]byte, error) {
	if r.in.Buffered() >= n && r.BytesLeftUntilLimit() >= int64(n) {
		if b, err := r.in.Peek(n); err == nil {
			_, _ = r.in.Discard(n)
			r.bytesRead += int64(n)
			return b, nil
		}
	}
	b := r.scratch[:n]
	if err := r.readExact(b); err != nil {
		return nil, err
	}
	return b, nil
}

// ReadUInt8 reads an uint8 from the underlying *Reader.
func (r *Reader) ReadUInt8() (uint8, error) {
	if r.BytesLeftUntilLimit() <= 0 {
		return 0, io.EOF
	}
	b, err := r.in.ReadByte()
	if err != nil {
		return 0, err
	}
	r.bytesRead++
	return b, nil
}

// ReadUInt16 reads an uint16 from the underlying *Reader.
func (r *Reader) ReadUInt16() (uint16, error) {
	b, err := r.readN(2)
	if err != nil {
		return 0, err
	}
	return r.bo.Uint16(b), nil
}

// ReadUInt32 reads an uint32 from the underlying *Reader.
func (r *Reader) ReadUInt32() (uint32, error) {
	b, err := r.readN(4)
	if err != nil {
		return 0, err
	}
	return r.bo.Uint32(b), nil
}

// ReadInt16 reads an int16 from the underlying *Reader.
func (r *Reader) ReadInt16() (int16, error) {
	v, err := r.ReadUInt16()
	return int16(v), err
}

// ReadInt32 reads an int32 from the underlying *Reader.
func (r *Reader) ReadInt32() (int32, error) {
	v, err := r.ReadUInt32()
	return int32(v), err
}

// ReadFloat32 reads a float32 from the underlying *Reader.
func (r *Reader) ReadFloat32() (float32, error) {
	v, err := r.ReadUInt32()
	if err != nil {
		return 0, err
	}
	return math.Float32frombits(v), nil
}

// ReadFloat64 reads a float64 from the underlying *Reader.
func (r *Reader) ReadFloat64() (float64, error) {
	b, err := r.readN(8)
	if err != nil {
		return 0, err
	}
	return math.Float64frombits(r.bo.Uint64(b)), nil
}

// ReadString reads a string from the underlying *Reader.
func (r *Reader) ReadString(n uint32) (string, error) {
	if n == 0 {
		return "", nil
	}
	left := r.BytesLeftUntilLimit()
	if left <= 0 {
		return "", io.EOF
	}
	if int64(n) > left {
		var drained int64
		for drained < left {
			chunk := left - drained
			if chunk > math.MaxInt {
				chunk = math.MaxInt
			}
			d, err := r.in.Discard(int(chunk))
			drained += int64(d)
			r.bytesRead += int64(d)
			if err != nil {
				if errors.Is(err, io.EOF) && drained > 0 {
					return "", io.ErrUnexpectedEOF
				}
				return "", err
			}
		}
		return "", io.ErrUnexpectedEOF
	}
	if int64(n) <= int64(r.in.Buffered()) {
		if b, err := r.in.Peek(int(n)); err == nil {
			s, decErr := r.cs.DecodeIdeographic(b)
			_, _ = r.in.Discard(int(n))
			r.bytesRead += int64(n)
			if decErr != nil {
				return "", decErr
			}
			return s, nil
		}
	}

	if n <= uint32(len(r.scratch)) {
		data := r.scratch[:n]
		if err := r.readExact(data); err != nil {
			return "", err
		}
		return r.cs.DecodeIdeographic(data)
	}
	if n <= maxReadStringPrealloc {
		data := make([]byte, n)
		if err := r.readExact(data); err != nil {
			return "", err
		}
		return r.cs.DecodeIdeographic(data)
	}

	var buf bytes.Buffer
	copied, err := io.CopyN(&buf, r.in, int64(n))
	r.bytesRead += copied
	if err != nil {
		if errors.Is(err, io.EOF) && copied > 0 {
			return "", io.ErrUnexpectedEOF
		}
		return "", err
	}
	return r.cs.DecodeIdeographic(buf.Bytes())
}

// Skip skips the *Reader ahead by n bytes.
func (r *Reader) Skip(n int64) error {
	if r.BytesLeftUntilLimit() < n {
		// not enough left to skip
		return ErrorInsufficientBytesLeft
	}
	if n <= 0 {
		return nil
	}

	for n > 0 {
		chunk := n
		if chunk > math.MaxInt {
			chunk = math.MaxInt
		}
		discarded, err := r.in.Discard(int(chunk))
		r.bytesRead += int64(discarded)
		n -= int64(discarded)
		if err != nil {
			return err
		}
	}
	return nil
}

// PushLimit creates a limit n bytes from the current position.
func (r *Reader) PushLimit(n int64) error {
	newLimit := r.bytesRead + n
	if newLimit > r.limit && r.limit != LimitReadUntilEOF {
		return fmt.Errorf("new limit exceeds current limit of buffer, new limit: %d, limit: %d", newLimit, r.limit)
	}

	// Add current limit to the stack
	r.limitStack = append(r.limitStack, r.limit)
	r.limit = newLimit
	return nil
}

// PopLimit removes the most recent limit set, and restores the limit before
// that one.
func (r *Reader) PopLimit() {
	if r.bytesRead < r.limit && r.limit != LimitReadUntilEOF {
		// didn't read all the way to the limit, so skip over what's left.
		_ = r.Skip(r.limit - r.bytesRead)
	}
	// TODO: return an error if trying to Pop the last limit off the slice
	last := len(r.limitStack) - 1
	r.limit = r.limitStack[last]
	r.limitStack = r.limitStack[:last]
}

func (r *Reader) IsLimitExhausted() bool {
	// if limit < 0 than we should read until EOF
	return (r.BytesLeftUntilLimit() <= 0 && r.limit != LimitReadUntilEOF)
}

func (r *Reader) SetTransferSyntax(bo binary.ByteOrder, implicit bool) {
	r.bo = bo
	r.implicit = implicit
}

// SetDeflate applies deflate decompression to the underlying *Reader for all
// subsequent reads. This should be set when working with a deflated
// transfer syntax. Right now this is expected to be called once when
// parsing the top level dicom data, and there is no facility to swap
// between deflate and non-deflate reading.
// This also sets the current limit to LimitReadUntilEOF, since the original
// limits (if any) will be based on uncompressed bytes.
func (r *Reader) SetDeflate() {
	r.in = bufio.NewReader(flate.NewReader(r.in))
	// TODO(https://github.com/suyashkumar/dicom/issues/320): consider always
	// having the top level limit read until EOF.
	r.limit = LimitReadUntilEOF // needed because original limits may not apply to the deflated *Reader
}

// IsImplicit returns if the currently set transfer syntax on this *Reader is
// implicit or not.
func (r *Reader) IsImplicit() bool { return r.implicit }

// SetCodingSystem sets the charset.CodingSystem to be used when ReadString
// is called.
func (r *Reader) SetCodingSystem(cs charset.CodingSystem) {
	r.cs = cs
}

// Peek reads and returns the next n bytes (if possible) without advancing the
// underlying reader.
func (r *Reader) Peek(n int) ([]byte, error) {
	return r.in.Peek(n)
}

// ByteOrder returns the current byte order.
func (r *Reader) ByteOrder() binary.ByteOrder {
	return r.bo
}
