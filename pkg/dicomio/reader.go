package dicomio

import (
	"bufio"
	"compress/flate"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"

	"github.com/suyashkumar/dicom/pkg/charset"
	"golang.org/x/text/encoding"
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
	cs                          charset.CodingSystem
	ideographicASCIITransparent bool
	scratch                     [128]byte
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
	if r.in.Buffered() >= 2 && r.BytesLeftUntilLimit() >= 2 {
		if b, err := r.in.Peek(2); err == nil {
			v := r.bo.Uint16(b)
			_, _ = r.in.Discard(2)
			r.bytesRead += 2
			return v, nil
		}
	}
	if err := r.readExact(r.scratch[:2]); err != nil {
		return 0, err
	}
	return r.bo.Uint16(r.scratch[:2]), nil
}

// ReadUInt32 reads an uint32 from the underlying *Reader.
func (r *Reader) ReadUInt32() (uint32, error) {
	if r.in.Buffered() >= 4 && r.BytesLeftUntilLimit() >= 4 {
		if b, err := r.in.Peek(4); err == nil {
			v := r.bo.Uint32(b)
			_, _ = r.in.Discard(4)
			r.bytesRead += 4
			return v, nil
		}
	}
	if err := r.readExact(r.scratch[:4]); err != nil {
		return 0, err
	}
	return r.bo.Uint32(r.scratch[:4]), nil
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
	if r.in.Buffered() >= 8 && r.BytesLeftUntilLimit() >= 8 {
		if b, err := r.in.Peek(8); err == nil {
			v := r.bo.Uint64(b)
			_, _ = r.in.Discard(8)
			r.bytesRead += 8
			return math.Float64frombits(v), nil
		}
	}
	if err := r.readExact(r.scratch[:8]); err != nil {
		return 0, err
	}
	return math.Float64frombits(r.bo.Uint64(r.scratch[:8])), nil
}

// Read2Bytes reads 2 raw bytes from the underlying *Reader without applying
// any character set decoding.
func (r *Reader) Read2Bytes() ([2]byte, error) {
	var out [2]byte
	if r.in.Buffered() >= 2 && r.BytesLeftUntilLimit() >= 2 {
		if b, err := r.in.Peek(2); err == nil {
			out[0] = b[0]
			out[1] = b[1]
			_, _ = r.in.Discard(2)
			r.bytesRead += 2
			return out, nil
		}
	}
	if err := r.readExact(r.scratch[:2]); err != nil {
		return out, err
	}
	out[0] = r.scratch[0]
	out[1] = r.scratch[1]
	return out, nil
}

func isASCII(data []byte) bool {
	for _, b := range data {
		if b >= 0x80 {
			return false
		}
	}
	return true
}

func decodeString(data []byte, d *encoding.Decoder) (string, error) {
	bytes, err := d.Bytes(data)
	if err != nil {
		return "", err
	}
	return string(bytes), nil
}

// ReadString reads a string from the underlying *Reader.
func (r *Reader) ReadString(n uint32) (string, error) {
	if n == 0 {
		return "", nil
	}
	left := r.BytesLeftUntilLimit()
	if int64(n) <= left && n <= uint32(r.in.Buffered()) {
		if b, err := r.in.Peek(int(n)); err == nil {
			var s string
			var decErr error
			if r.cs.Ideographic == nil || (r.ideographicASCIITransparent && isASCII(b)) {
				s = string(b)
			} else {
				s, decErr = decodeString(b, r.cs.Ideographic)
			}
			_, _ = r.in.Discard(int(n))
			r.bytesRead += int64(n)
			if decErr != nil {
				return "", decErr
			}
			return s, nil
		}
	}

	var data []byte
	if n <= uint32(len(r.scratch)) {
		data = r.scratch[:n]
	} else {
		data = make([]byte, n)
	}
	if err := r.readExact(data); err != nil {
		return "", err
	}
	if r.cs.Ideographic == nil || (r.ideographicASCIITransparent && isASCII(data)) {
		return string(data), nil
	}
	return decodeString(data, r.cs.Ideographic)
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
	r.ideographicASCIITransparent = charset.IsASCIITransparent(cs.Ideographic)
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
