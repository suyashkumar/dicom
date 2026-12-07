package dicom

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"math/bits"
	"slices"
	"sync"

	"github.com/suyashkumar/dicom/pkg/dicomio"
	"github.com/suyashkumar/dicom/pkg/frame"
	"github.com/suyashkumar/dicom/pkg/tag"
	"github.com/suyashkumar/dicom/pkg/uid"
	"github.com/suyashkumar/dicom/pkg/vrraw"
)

const (
	defaultWriteBufSize = 64 * 1024
	pixelChunkSize      = 32 * 1024
)

var (
	writeBufPool = sync.Pool{
		New: func() any {
			return bufio.NewWriterSize(nil, defaultWriteBufSize)
		},
	}
	pixelChunkPool = sync.Pool{
		New: func() any {
			return new([pixelChunkSize]byte)
		},
	}
)

var (
	// ErrorUnimplemented is for not yet finished things.
	ErrorUnimplemented = errors.New("this functionality is not yet implemented")
	// ErrorMismatchValueTypeAndVR is for when there's a discrepancy between the ValueType and what the VR specifies.
	ErrorMismatchValueTypeAndVR = errors.New("ValueType does not match the VR required")
	// ErrorUnexpectedValueType indicates an unexpected value type was seen.
	ErrorUnexpectedValueType = errors.New("Unexpected ValueType")
	// ErrorUnsupportedBitsPerSample indicates that the BitsPerSample in this
	// Dataset is not supported when unpacking native PixelData.
	ErrorUnsupportedBitsPerSample          = errors.New("unsupported BitsPerSample value")
	errorDeflatedTransferSyntaxUnsupported = errors.New("deflated explicit vr little endian transfer syntax not yet support on write (https://github.com/suyashkumar/dicom/issues/323)")
)

// Writer is a struct that allows element-by element writing to a DICOM writer.
type Writer struct {
	writer *dicomio.Writer
	optSet *writeOptSet
}

// NewWriter returns a new Writer, that points to the provided io.Writer.
func NewWriter(out io.Writer, opts ...WriteOption) (*Writer, error) {
	optSet := toWriteOptSet(opts...)
	if err := optSet.validate(); err != nil {
		return nil, err
	}
	w := dicomio.NewWriter(out, nil, false)

	return &Writer{
		writer: w,
		optSet: optSet,
	}, nil
}

// SetTransferSyntax sets the transfer syntax for the underlying dicomio.Writer.
func (w *Writer) SetTransferSyntax(bo binary.ByteOrder, implicit bool) {
	w.writer.SetTransferSyntax(bo, implicit)
}

// writeDataset writes the provided DICOM dataset to the Writer, including headers if available.
func (w *Writer) writeDataset(ds Dataset) error {
	var metaElems []*Element
	for _, elem := range ds.Elements {
		if elem.Tag.Group == tag.MetadataGroup {
			metaElems = append(metaElems, elem)
		}
	}

	err := writeFileHeader(w.writer, &ds, metaElems, *w.optSet)
	if err != nil {
		return err
	}

	bo, implicit, err := ds.transferSyntax()
	if errors.Is(err, ErrorElementNotFound) && w.optSet.defaultMissingTransferSyntax {
		bo = binary.LittleEndian
		implicit = true
	} else if errors.Is(err, ErrorElementNotFound) && w.optSet.overrideMissingTransferSyntaxUID != "" {
		bo, implicit, err = uid.ParseTransferSyntaxUID(w.optSet.overrideMissingTransferSyntaxUID)
		if err != nil {
			return err
		}
	} else if err != nil {
		return err
	}

	w.writer.SetTransferSyntax(bo, implicit)

	for _, elem := range ds.Elements {
		if elem.Tag.Group != tag.MetadataGroup {
			err = writeElement(w.writer, elem, *w.optSet)
			if err != nil {
				return err
			}
		}
	}

	return nil
}

// WriteElement writes a single DICOM element to a Writer.
func (w *Writer) WriteElement(e *Element) error {
	return writeElement(w.writer, e, *w.optSet)
}

// Write will write the input DICOM dataset to the provided io.Writer as a complete DICOM (including any header
// information if available).
func Write(out io.Writer, ds Dataset, opts ...WriteOption) error {
	var bw *bufio.Writer
	switch out.(type) {
	case *bufio.Writer, *bytes.Buffer:
		// Already buffered in memory.
	default:
		bw = writeBufPool.Get().(*bufio.Writer)
		bw.Reset(out)
		defer func() {
			bw.Reset(nil)
			writeBufPool.Put(bw)
		}()
		out = bw
	}

	w, err := NewWriter(out, opts...)
	if err != nil {
		return err
	}
	err = w.writeDataset(ds)
	if bw != nil && err == nil {
		err = bw.Flush()
	}
	return err
}

// WriteOption represents an option that can be passed to WriteDataset. Later options will override previous options if
// applicable.
type WriteOption func(*writeOptSet)

// SkipVRVerification returns a WriteOption that skips VR verification.
func SkipVRVerification() WriteOption {
	return func(set *writeOptSet) {
		set.skipVRVerification = true
	}
}

// SkipValueTypeVerification returns WriteOption function that skips checking ValueType
// for concurrency with VR and casting
func SkipValueTypeVerification() WriteOption {
	return func(set *writeOptSet) {
		set.skipValueTypeVerification = true
	}
}

// DefaultMissingTransferSyntax returns a WriteOption indicating that a missing
// transferSyntax should not raise an error, and instead the default
// LittleEndian Implicit transfer syntax should be used and written out as a
// Metadata element in the Dataset.
// TODO(suyashkumar): consider deprecating in favor of
// OverrideMissingTransferSyntax.
func DefaultMissingTransferSyntax() WriteOption {
	return func(set *writeOptSet) {
		set.defaultMissingTransferSyntax = true
	}
}

// OverrideMissingTransferSyntax indicates that if the Dataset to be written
// does _not_ have a transfer syntax UID in its metadata, the Dataset should
// be written out with the provided transfer syntax UID if possible. A
// transfer syntax uid element with the specified transfer syntax will be
// written to the metadata as well.
//
// If the Writer is unable to recognize or write the dataset using the provided
// transferSyntaxUID, an error will be returned at initialization time.
func OverrideMissingTransferSyntax(transferSyntaxUID string) WriteOption {
	return func(set *writeOptSet) {
		set.overrideMissingTransferSyntaxUID = transferSyntaxUID
	}
}

// skipWritingTransferSyntaxForTests is a test WriteOption that cause Write to skip
// writing the transfer syntax uid element in the DICOM metadata. When used in
// combination with OverrideMissingTransferSyntax, this can be used to set the
// TransferSyntax for the written dataset without writing the actual transfer
// syntax element to the metadata.
func skipWritingTransferSyntaxForTests() WriteOption {
	return func(set *writeOptSet) {
		set.skipWritingTransferSyntaxForTests = true
	}
}

// writeOptSet represents the flattened option set after all WriteOptions have been applied.
type writeOptSet struct {
	skipVRVerification                bool
	skipValueTypeVerification         bool
	defaultMissingTransferSyntax      bool
	overrideMissingTransferSyntaxUID  string
	skipWritingTransferSyntaxForTests bool
}

func (w *writeOptSet) validate() error {
	if w.overrideMissingTransferSyntaxUID != "" {
		if _, _, err := uid.ParseTransferSyntaxUID(w.overrideMissingTransferSyntaxUID); err != nil {
			return fmt.Errorf("unable to parse OverrideMissingTransferSyntax transfer syntax uid %v due to: %s", w.overrideMissingTransferSyntaxUID, err)
		}
	}
	return nil
}

func toWriteOptSet(opts ...WriteOption) *writeOptSet {
	optSet := &writeOptSet{}
	for _, opt := range opts {
		opt(optSet)
	}
	return optSet
}

func writeFileHeader(w *dicomio.Writer, ds *Dataset, metaElems []*Element, opts writeOptSet) error {
	// File headers are always written in littleEndian explicit
	w.SetTransferSyntax(binary.LittleEndian, false)

	metaBytes := &bytes.Buffer{}
	subWriter := dicomio.NewWriter(metaBytes, binary.LittleEndian, false)
	tagsUsed := make(map[tag.Tag]bool)
	tagsUsed[tag.FileMetaInformationGroupLength] = true

	err := writeMetaElem(subWriter, tag.FileMetaInformationVersion, ds, &tagsUsed, opts)
	if err != nil && !errors.Is(err, ErrorElementNotFound) {
		return err
	}
	err = writeMetaElem(subWriter, tag.MediaStorageSOPClassUID, ds, &tagsUsed, opts)
	if err != nil && !errors.Is(err, ErrorElementNotFound) {
		return err
	}
	err = writeMetaElem(subWriter, tag.MediaStorageSOPInstanceUID, ds, &tagsUsed, opts)
	if err != nil && !errors.Is(err, ErrorElementNotFound) {
		return err
	}

	if !opts.skipWritingTransferSyntaxForTests {
		err = writeMetaElem(subWriter, tag.TransferSyntaxUID, ds, &tagsUsed, opts)

		if errors.Is(err, ErrorElementNotFound) && opts.defaultMissingTransferSyntax {
			// Write the default transfer syntax
			if err = writeElement(subWriter, mustNewElement(tag.TransferSyntaxUID, []string{uid.ImplicitVRLittleEndian}), opts); err != nil {
				return err
			}
		} else if errors.Is(err, ErrorElementNotFound) && opts.overrideMissingTransferSyntaxUID != "" {
			// Write the override transfer syntax
			if err = writeElement(subWriter, mustNewElement(tag.TransferSyntaxUID, []string{opts.overrideMissingTransferSyntaxUID}), opts); err != nil {
				return err
			}
		} else if err != nil {
			// Return the error if none of the above conditions/overrides apply.
			return err
		}
	}

	for _, elem := range metaElems {
		if elem.Tag.Group == tag.MetadataGroup {
			if _, ok := tagsUsed[elem.Tag]; !ok {
				err = writeElement(subWriter, elem, opts)
				if err != nil {
					return err
				}
			}
		}
	}

	if err := w.WriteZeros(128); err != nil {
		return err
	}
	if err := w.WriteString(magicWord); err != nil {
		return err
	}
	lengthElem, err := NewElement(tag.FileMetaInformationGroupLength, []int{len(metaBytes.Bytes())})
	if err != nil {
		return err
	}

	err = writeElement(w, lengthElem, opts)
	if err != nil {
		return err
	}
	err = w.WriteBytes(metaBytes.Bytes())
	if err != nil {
		return err
	}

	return nil
}

func writeElement(w *dicomio.Writer, elem *Element, opts writeOptSet) error {
	vr, err := verifyVROrDefault(elem.Tag, elem.RawValueRepresentation, opts)
	if err != nil {
		return err
	}

	if !opts.skipValueTypeVerification && elem.Value != nil {
		if err := verifyValueType(elem.Tag, elem.Value, vr); err != nil {
			return err
		}
	}

	if elem.Value == nil {
		return encodeElementHeader(w, elem.Tag, vr, elem.ValueLength)
	}

	if elem.ValueLength == tag.VLUndefinedLength {
		switch elem.Value.(type) {
		case *stringsValue, *bytesValue, *intsValue:
			return fmt.Errorf("encoding undefined-length element not yet supported: %v", elem.Tag)
		}
	}

	switch val := elem.Value.(type) {
	case *stringsValue:
		length, err := stringsEncodedLen(val.value)
		if err != nil {
			return err
		}
		if err := encodeElementHeader(w, elem.Tag, vr, length); err != nil {
			return err
		}
		return writeStrings(w, val.value, vr)

	case *bytesValue:
		switch vr {
		case vrraw.OtherWord, vrraw.Unknown:
			if len(val.value)%2 != 0 {
				return ErrorOWRequiresEvenVL
			}
			length, err := checkUint32VL(uint64(len(val.value)), "bytes element")
			if err != nil {
				return err
			}
			if err := encodeElementHeader(w, elem.Tag, vr, length); err != nil {
				return err
			}
			return w.WriteBytes(val.value)
		case vrraw.OtherByte:
			rawLen := uint64(len(val.value))
			if rawLen%2 == 1 {
				rawLen++
			}
			length, err := checkUint32VL(rawLen, "bytes element")
			if err != nil {
				return err
			}
			if err := encodeElementHeader(w, elem.Tag, vr, length); err != nil {
				return err
			}
			return writeOtherByteString(w, val.value)
		default:
			return ErrorMismatchValueTypeAndVR
		}

	case *intsValue:
		switch vr {
		// TODO(suyashkumar): consider additional validation of VR=AT elements.
		case vrraw.UnsignedShort, vrraw.SignedShort, vrraw.AttributeTag:
			length, err := checkScaledUint32VL(len(val.value), 2, "ints element")
			if err != nil {
				return err
			}
			if err := encodeElementHeader(w, elem.Tag, vr, length); err != nil {
				return err
			}
			for _, v := range val.value {
				if err := w.WriteUInt16(uint16(v)); err != nil {
					return err
				}
			}
			return nil
		case vrraw.UnsignedLong, vrraw.SignedLong:
			length, err := checkScaledUint32VL(len(val.value), 4, "ints element")
			if err != nil {
				return err
			}
			if err := encodeElementHeader(w, elem.Tag, vr, length); err != nil {
				return err
			}
			for _, v := range val.value {
				if err := w.WriteUInt32(uint32(v)); err != nil {
					return err
				}
			}
			return nil
		default:
			if len(val.value) > 0 {
				return ErrorMismatchValueTypeAndVR
			}
			return encodeElementHeader(w, elem.Tag, vr, 0)
		}

	case *floatsValue:
		var length uint32
		if elem.ValueLength == tag.VLUndefinedLength {
			length = tag.VLUndefinedLength
		} else {
			var err error
			switch vr {
			case vrraw.FloatingPointSingle:
				length, err = checkScaledUint32VL(len(val.value), 4, "floats element")
			case vrraw.FloatingPointDouble:
				length, err = checkScaledUint32VL(len(val.value), 8, "floats element")
			}
			if err != nil {
				return err
			}
		}
		if err := encodeElementHeader(w, elem.Tag, vr, length); err != nil {
			return err
		}
		return writeFloats(w, val.value, vr)

	case *pixelDataValue:
		image := &val.PixelDataInfo
		if elem.ValueLength == tag.VLUndefinedLength {
			if err := validateEncapsulatedPixelData(image); err != nil {
				return err
			}
			if err := encodeElementHeader(w, elem.Tag, vr, tag.VLUndefinedLength); err != nil {
				return err
			}
			return writeEncapsulatedPixelData(w, image)
		}
		length, needsPad, err := validateAndComputeNativePixelDataLength(image)
		if err != nil {
			return err
		}
		if err := encodeElementHeader(w, elem.Tag, vr, length); err != nil {
			return err
		}
		return writeNativePixelData(w, image, needsPad)

	case *sequencesValue:
		if vr == vrraw.Sequence || elem.ValueLength == tag.VLUndefinedLength {
			if err := encodeElementHeader(w, elem.Tag, vr, tag.VLUndefinedLength); err != nil {
				return err
			}
			return writeSequence(w, elem.Tag, val.value, vr, tag.VLUndefinedLength, opts)
		}
		// Defined-length non-SQ sequence (e.g. UN with defined VL): buffer to compute exact length.
		var valueData bytes.Buffer
		bo, implicit := w.GetTransferSyntax()
		subWriter := dicomio.NewWriter(&valueData, bo, implicit)
		if err := writeSequence(subWriter, elem.Tag, val.value, vr, elem.ValueLength, opts); err != nil {
			return err
		}
		length, err := checkUint32VL(uint64(valueData.Len()), "sequence element")
		if err != nil {
			return err
		}
		if err := encodeElementHeader(w, elem.Tag, vr, length); err != nil {
			return err
		}
		return w.WriteBytes(valueData.Bytes())

	case *SequenceItemValue:
		if elem.ValueLength == tag.VLUndefinedLength {
			if err := encodeElementHeader(w, elem.Tag, vr, tag.VLUndefinedLength); err != nil {
				return err
			}
			return writeSequenceItem(w, elem.Tag, val.elements, vr, tag.VLUndefinedLength, opts)
		}
		var valueData bytes.Buffer
		bo, implicit := w.GetTransferSyntax()
		subWriter := dicomio.NewWriter(&valueData, bo, implicit)
		if err := writeSequenceItem(subWriter, elem.Tag, val.elements, vr, elem.ValueLength, opts); err != nil {
			return err
		}
		length, err := checkUint32VL(uint64(valueData.Len()), "sequence item")
		if err != nil {
			return err
		}
		if err := encodeElementHeader(w, elem.Tag, vr, length); err != nil {
			return err
		}
		return w.WriteBytes(valueData.Bytes())

	default:
		return fmt.Errorf("ValueType not supported")
	}
}

func writeMetaElem(w *dicomio.Writer, t tag.Tag, ds *Dataset, tagsUsed *map[tag.Tag]bool, optSet writeOptSet) error {
	elem, err := ds.FindElementByTag(t)
	if err != nil {
		return err
	}
	if elem.Tag == tag.TransferSyntaxUID {
		if sv, ok := elem.Value.(*stringsValue); ok && len(sv.value) > 0 && sv.value[0] == uid.DeflatedExplicitVRLittleEndian {
			return errorDeflatedTransferSyntaxUnsupported
		}
	}
	err = writeElement(w, elem, optSet)
	if err != nil {
		return err
	}
	(*tagsUsed)[t] = true
	return nil
}

func verifyVROrDefault(t tag.Tag, vr string, opts writeOptSet) (string, error) {
	// If our VR is not blank and we are skipping VF verification, nothing needs to be
	// done, so we can immediately return.
	if vr != "" && opts.skipVRVerification {
		return vr, nil
	}

	// Otherwise, get our tag info.
	tagInfo, err := tag.Find(t)
	if err != nil {
		// If we cannot find information about the tag and our VR is blank, we will use
		// "UN" (Unknown). Otherwise we will fallback to the caller's VR and trust that
		// they know more about this tag than we do. This could be a private tag, or a
		// tag from a newer version of the DICOM spec.
		if vr == "" {
			vr = vrraw.Unknown
		}
		return vr, nil
	}

	if vr == "" {
		// Otherwise if we did find it, and our VR is blank, we'll return the known vr
		// we just pulled.
		return tagInfo.VRs[0], nil
	}

	// Verify the VR on the way out if the caller wants it.
	if !opts.skipVRVerification && !slices.Contains(tagInfo.VRs, vr) {
		return "", fmt.Errorf("ERROR dicomio.verifyElement: VR mismatch for tag %v. Element.VR=%v, but DICOM standard defines VR to be %v",
			tag.DebugString(t), vr, tagInfo.VRs)
	}

	return vr, nil
}

func verifyValueType(t tag.Tag, value Value, vr string) error {
	valueType := value.ValueType()
	var ok bool
	switch vr {
	case vrraw.UnsignedShort, vrraw.UnsignedLong, vrraw.SignedLong, vrraw.SignedShort, vrraw.AttributeTag:
		ok = valueType == Ints
	case vrraw.Sequence:
		ok = valueType == Sequences
	case "NA":
		ok = valueType == SequenceItem
	case vrraw.OtherWord, vrraw.OtherByte:
		if t == tag.PixelData {
			ok = valueType == PixelData
		} else {
			ok = valueType == Bytes
		}
	case vrraw.Unknown:
		ok = valueType == Bytes || valueType == Sequences
	case vrraw.FloatingPointSingle, vrraw.FloatingPointDouble:
		ok = valueType == Floats
	default:
		ok = valueType == Strings
	}

	if !ok {
		return fmt.Errorf("ValueType does not match the specified type in the VR")
	}
	return nil
}

func errOddValueLength(t tag.Tag, vl uint32) error {
	return fmt.Errorf("ERROR dicomio.writeTag: Value Length must be even, but for Tag=%v, ValueLength=%v",
		tag.DebugString(t), vl)
}

func checkUint32VL(n uint64, what string) (uint32, error) {
	if n >= uint64(tag.VLUndefinedLength) {
		return 0, fmt.Errorf("%s length %d exceeds maximum uint32 VL", what, n)
	}
	return uint32(n), nil
}

func checkScaledUint32VL(count int, elemSize uint64, what string) (uint32, error) {
	hi, total := bits.Mul64(uint64(count), elemSize)
	if hi != 0 {
		return 0, fmt.Errorf("%s length exceeds maximum uint32 VL", what)
	}
	return checkUint32VL(total, what)
}

func writeRawItem(w *dicomio.Writer, data []byte) error {
	length, err := checkUint32VL(uint64(len(data)), "encapsulated item")
	if err != nil {
		return err
	}
	if err := encodeElementHeader(w, tag.Item, "NA", length); err != nil {
		return err
	}
	return w.WriteBytes(data)
}

func writeBasicOffsetTable(w *dicomio.Writer, offsets []uint32) error {
	length, err := checkScaledUint32VL(len(offsets), 4, "basic offset table")
	if err != nil {
		return err
	}
	if err := encodeElementHeader(w, tag.Item, "NA", length); err != nil {
		return err
	}
	for _, offset := range offsets {
		if err := w.WriteUInt32(offset); err != nil {
			return err
		}
	}
	return nil
}

func encodeElementHeader(w *dicomio.Writer, t tag.Tag, vr string, vl uint32) error {
	if vl%2 != 0 && vl != tag.VLUndefinedLength {
		return errOddValueLength(t, vl)
	}

	// Rectify Undefined Length VL
	if vl == 0xffff {
		vl = tag.VLUndefinedLength
	}

	if vr == vrraw.Sequence {
		// We are going to write these out with undefined length always.
		vl = tag.VLUndefinedLength
	}

	// We want to make sure there is any VR unless this is a Sequence delimiter.
	if len(vr) != 2 && vl != tag.VLUndefinedLength && t != tag.SequenceDelimitationItem && t != tag.ItemDelimitationItem {
		return fmt.Errorf("ERROR dicomio.writeVRVL: Value Representation must be of length 2, e.g. 'UN'. For tag=%v, it was RawValueRepresentation=%v",
			tag.DebugString(t), vr)
	}

	if err := w.WriteUInt16(t.Group); err != nil {
		return err
	}
	if err := w.WriteUInt16(t.Element); err != nil {
		return err
	}

	_, implicit := w.GetTransferSyntax()
	if t.Group == tag.GroupSeqItem {
		implicit = true
	}

	if implicit {
		return w.WriteUInt32(vl)
	}

	if err := w.WriteString(vr); err != nil {
		return err
	}
	switch vr {
	case "NA", vrraw.OtherByte, vrraw.OtherDouble, vrraw.OtherFloat,
		vrraw.OtherLong, vrraw.OtherWord, vrraw.Sequence, vrraw.Unknown,
		vrraw.UnlimitedCharacters, vrraw.UniversalResourceIdentifier,
		vrraw.UnlimitedText:
		if err := w.WriteZeros(2); err != nil {
			return err
		}
		return w.WriteUInt32(vl)
	default:
		return w.WriteUInt16(uint16(vl))
	}
}

func stringsEncodedLen(values []string) (uint32, error) {
	if len(values) == 0 {
		return 0, nil
	}
	totalLen := uint64(len(values) - 1)
	for _, substr := range values {
		var carry uint64
		totalLen, carry = bits.Add64(totalLen, uint64(len(substr)), 0)
		if carry != 0 {
			return 0, fmt.Errorf("string element length overflow")
		}
	}
	if totalLen%2 == 1 {
		var carry uint64
		totalLen, carry = bits.Add64(totalLen, 1, 0)
		if carry != 0 {
			return 0, fmt.Errorf("string element length overflow")
		}
	}
	return checkUint32VL(totalLen, "string element")
}

func writeStrings(w *dicomio.Writer, values []string, vr string) error {
	var totalLen uint64
	for i, substr := range values {
		if i > 0 {
			if err := w.WriteByte('\\'); err != nil {
				return err
			}
			totalLen++
		}
		if err := w.WriteString(substr); err != nil {
			return err
		}
		totalLen += uint64(len(substr))
	}
	if totalLen%2 == 1 {
		switch vr {
		case vrraw.DateTime, vrraw.LongString, vrraw.LongText, vrraw.PersonName,
			vrraw.ShortString, vrraw.ShortText, vrraw.UnlimitedText,
			vrraw.DecimalString, vrraw.CodeString, vrraw.Time, vrraw.ApplicationEntity,
			vrraw.IntegerString, vrraw.Unknown:
			if err := w.WriteByte(' '); err != nil { // https://dicom.nema.org/medical/dicom/current/output/html/part05.html#sect_6.2
				return err
			}
		default:
			if err := w.WriteByte(0); err != nil {
				return err
			}
		}
	}
	return nil
}

func writeBytes(w *dicomio.Writer, values []byte, vr string) error {
	switch vr {
	case vrraw.OtherWord, vrraw.Unknown:
		return writeOtherWordString(w, values)
	case vrraw.OtherByte:
		return writeOtherByteString(w, values)
	default:
		return ErrorMismatchValueTypeAndVR
	}
}

func writeFloats(w *dicomio.Writer, floats []float64, vr string) error {
	switch vr {
	case vrraw.FloatingPointSingle:
		for _, fl := range floats {
			// NOTE: this is a conversion from float64 -> float32 which may lead to a loss in precision. The assumption
			// is that the value sitting in the float64 was originally at float32 precision if the VR is FL for this
			// element. We will need to revisit this. Maybe we can detect if there will be a loss of precision and if so
			// indicate an error or warning.
			if err := w.WriteFloat32(float32(fl)); err != nil {
				return err
			}
		}
	case vrraw.FloatingPointDouble:
		for _, fl := range floats {
			if err := w.WriteFloat64(fl); err != nil {
				return err
			}
		}
	}
	return nil
}

func nativeFrameSlice[T uint8 | uint16 | uint32](f frame.INativeFrame, frameIdx, expectedSamples int) ([]T, error) {
	var rawSlice []T
	var ok bool
	if nf, isNF := f.(*frame.NativeFrame[T]); isNF {
		rawSlice, ok = nf.RawData, true
	} else {
		rawSlice, ok = f.RawDataSlice().([]T)
	}
	if !ok {
		return nil, fmt.Errorf("got frame with bitsAllocated=%d but can't assert RawDataSlice to %T", f.BitsPerSample(), rawSlice)
	}
	if len(rawSlice) < expectedSamples {
		return nil, fmt.Errorf("native frame %d has %d samples, expected at least %d", frameIdx, len(rawSlice), expectedSamples)
	}
	return rawSlice[:expectedSamples], nil
}

func validateEncapsulatedPixelData(image *PixelDataInfo) error {
	if _, err := checkScaledUint32VL(len(image.Offsets), 4, "basic offset table"); err != nil {
		return err
	}
	for i, fr := range image.Frames {
		if fr == nil {
			return fmt.Errorf("encapsulated frame %d is nil", i)
		}
		vl, err := checkUint32VL(uint64(len(fr.EncapsulatedData.Data)), "encapsulated frame")
		if err != nil {
			return err
		}
		if vl%2 != 0 {
			return errOddValueLength(tag.Item, vl)
		}
	}
	return nil
}

func validateAndComputeNativePixelDataLength(image *PixelDataInfo) (uint32, bool, error) {
	if image.IntentionallySkipped {
		return 0, false, nil
	}
	if image.IntentionallyUnprocessed {
		vl, err := checkUint32VL(uint64(len(image.UnprocessedValueData)), "unprocessed pixel data")
		return vl, false, err
	}
	if len(image.Frames) == 0 {
		return 0, false, nil
	}
	if image.Frames[0] == nil || image.Frames[0].NativeData == nil {
		return 0, false, fmt.Errorf("native frame 0 has nil NativeData")
	}
	rows := image.Frames[0].NativeData.Rows()
	cols := image.Frames[0].NativeData.Cols()
	if rows < 0 || cols < 0 {
		return 0, false, fmt.Errorf("invalid frame dimensions: rows=%d cols=%d", rows, cols)
	}
	hi, numPixels := bits.Mul64(uint64(rows), uint64(cols))
	if hi != 0 || numPixels > math.MaxInt {
		return 0, false, fmt.Errorf("frame pixel count overflow: rows=%d cols=%d", rows, cols)
	}

	// Pass 1: validate metadata, arithmetic overflow, and uint32 VL ceiling across all frames.
	var rawBytes uint64
	for frameIdx, fr := range image.Frames {
		if fr == nil || fr.NativeData == nil {
			return 0, false, fmt.Errorf("native frame %d has nil NativeData", frameIdx)
		}
		currFrameData := fr.NativeData
		spp := currFrameData.SamplesPerPixel()
		if spp < 0 {
			return 0, false, fmt.Errorf("native frame %d has invalid SamplesPerPixel: %d", frameIdx, spp)
		}
		hi, expectedSamples64 := bits.Mul64(numPixels, uint64(spp))
		if hi != 0 || expectedSamples64 > math.MaxInt {
			return 0, false, fmt.Errorf("native frame %d sample count overflow", frameIdx)
		}

		var bytesPerSample uint64
		switch currFrameData.BitsPerSample() {
		case 8:
			bytesPerSample = 1
		case 16:
			bytesPerSample = 2
		case 32:
			bytesPerSample = 4
		default:
			return 0, false, ErrorUnsupportedBitsPerSample
		}

		hi, frameBytes := bits.Mul64(expectedSamples64, bytesPerSample)
		if hi != 0 {
			return 0, false, fmt.Errorf("native frame %d byte length overflow", frameIdx)
		}
		var carry uint64
		rawBytes, carry = bits.Add64(rawBytes, frameBytes, 0)
		if carry != 0 {
			return 0, false, fmt.Errorf("native pixel data byte length overflow")
		}
	}

	// If the byte length is not even, 1 padding byte will be appended.
	// https://dicom.nema.org/medical/dicom/current/output/html/part05.html#sect_8.1.1
	needsPad := rawBytes%2 != 0
	totalBytes := rawBytes
	if needsPad {
		var carry uint64
		totalBytes, carry = bits.Add64(totalBytes, 1, 0)
		if carry != 0 {
			return 0, false, fmt.Errorf("native pixel data byte length overflow")
		}
	}
	vl, err := checkUint32VL(totalBytes, "native pixel data")
	if err != nil {
		return 0, false, err
	}

	// Pass 2: verify each frame's concrete slice type and length.
	for frameIdx, fr := range image.Frames {
		currFrameData := fr.NativeData
		expectedSamples := int(numPixels) * currFrameData.SamplesPerPixel()
		switch currFrameData.BitsPerSample() {
		case 8:
			_, err = nativeFrameSlice[uint8](currFrameData, frameIdx, expectedSamples)
		case 16:
			_, err = nativeFrameSlice[uint16](currFrameData, frameIdx, expectedSamples)
		case 32:
			_, err = nativeFrameSlice[uint32](currFrameData, frameIdx, expectedSamples)
		}
		if err != nil {
			return 0, false, err
		}
	}

	return vl, needsPad, nil
}

func writeEncapsulatedPixelData(w *dicomio.Writer, image *PixelDataInfo) error {
	if err := writeBasicOffsetTable(w, image.Offsets); err != nil {
		return err
	}
	for _, fr := range image.Frames {
		if err := writeRawItem(w, fr.EncapsulatedData.Data); err != nil {
			return err
		}
	}
	return encodeElementHeader(w, tag.SequenceDelimitationItem, "", 0)
}

func encodeUint16Chunk(bo binary.ByteOrder, dst []byte, src []uint16) {
	switch bo {
	case binary.LittleEndian:
		for i, v := range src {
			binary.LittleEndian.PutUint16(dst[i*2:], v)
		}
	case binary.BigEndian:
		for i, v := range src {
			binary.BigEndian.PutUint16(dst[i*2:], v)
		}
	default:
		for i, v := range src {
			bo.PutUint16(dst[i*2:], v)
		}
	}
}

func encodeUint32Chunk(bo binary.ByteOrder, dst []byte, src []uint32) {
	switch bo {
	case binary.LittleEndian:
		for i, v := range src {
			binary.LittleEndian.PutUint32(dst[i*4:], v)
		}
	case binary.BigEndian:
		for i, v := range src {
			binary.BigEndian.PutUint32(dst[i*4:], v)
		}
	default:
		for i, v := range src {
			bo.PutUint32(dst[i*4:], v)
		}
	}
}

func writeNativeChunked[T uint16 | uint32](w *dicomio.Writer, bo binary.ByteOrder, buf *[pixelChunkSize]byte, samples []T, elemSize int, encode func(binary.ByteOrder, []byte, []T)) error {
	maxSamples := pixelChunkSize / elemSize
	for off := 0; off < len(samples); off += maxSamples {
		src := samples[off:min(off+maxSamples, len(samples))]
		dst := buf[:len(src)*elemSize]
		encode(bo, dst, src)
		if err := w.WriteBytes(dst); err != nil {
			return err
		}
	}
	return nil
}

func writeNativePixelData(w *dicomio.Writer, image *PixelDataInfo, needsPad bool) error {
	if image.IntentionallySkipped {
		return nil
	}
	// For now, IntentionallyUnprocessed will only happen for Native PixelData.
	if image.IntentionallyUnprocessed {
		return w.WriteBytes(image.UnprocessedValueData)
	}
	if len(image.Frames) == 0 {
		return nil
	}
	numPixels := image.Frames[0].NativeData.Rows() * image.Frames[0].NativeData.Cols()
	bo, _ := w.GetTransferSyntax()

	var chunkPtr *[pixelChunkSize]byte
	defer func() {
		if chunkPtr != nil {
			pixelChunkPool.Put(chunkPtr)
		}
	}()

	for frameIdx, fr := range image.Frames {
		currFrameData := fr.NativeData
		expectedSamples := numPixels * currFrameData.SamplesPerPixel()
		if expectedSamples == 0 {
			continue
		}
		switch currFrameData.BitsPerSample() {
		case 8:
			rawSlice, err := nativeFrameSlice[uint8](currFrameData, frameIdx, expectedSamples)
			if err != nil {
				return err
			}
			if err := w.WriteBytes(rawSlice); err != nil {
				return err
			}
		case 16:
			rawSlice, err := nativeFrameSlice[uint16](currFrameData, frameIdx, expectedSamples)
			if err != nil {
				return err
			}
			if chunkPtr == nil {
				chunkPtr = pixelChunkPool.Get().(*[pixelChunkSize]byte)
			}
			if err := writeNativeChunked(w, bo, chunkPtr, rawSlice, 2, encodeUint16Chunk); err != nil {
				return err
			}
		case 32:
			rawSlice, err := nativeFrameSlice[uint32](currFrameData, frameIdx, expectedSamples)
			if err != nil {
				return err
			}
			if chunkPtr == nil {
				chunkPtr = pixelChunkPool.Get().(*[pixelChunkSize]byte)
			}
			if err := writeNativeChunked(w, bo, chunkPtr, rawSlice, 4, encodeUint32Chunk); err != nil {
				return err
			}
		default:
			return ErrorUnsupportedBitsPerSample
		}
	}

	// If the byte length is not even, append 1 padding byte to make it even.
	// https://dicom.nema.org/medical/dicom/current/output/html/part05.html#sect_8.1.1
	if needsPad {
		return w.WriteByte(0)
	}
	return nil
}

func writePixelData(w *dicomio.Writer, t tag.Tag, value Value, vr string, vl uint32) error {
	image := &value.(*pixelDataValue).PixelDataInfo

	if vl == tag.VLUndefinedLength {
		if err := validateEncapsulatedPixelData(image); err != nil {
			return err
		}
		return writeEncapsulatedPixelData(w, image)
	}
	_, needsPad, err := validateAndComputeNativePixelDataLength(image)
	if err != nil {
		return err
	}
	return writeNativePixelData(w, image, needsPad)
}

func writeSequence(w *dicomio.Writer, t tag.Tag, values []*SequenceItemValue, vr string, vl uint32, opts writeOptSet) error {
	// We always write out sequences using the undefined length encoding.
	// Note: we currently don't validate that the length of the sequence matches
	// the VL if it's not undefined VL.
	// More details about the sequence structure can be found at:
	// https://dicom.nema.org/medical/dicom/current/output/chtml/part05/sect_7.5.html

	// Write out the items.
	for _, seqItem := range values {
		if err := writeSequenceItem(w, t, seqItem.elements, vr, vl, opts); err != nil {
			return err
		}
	}

	// Write Sequence Delimitation Item (group 0xfffe is always implicit VR).
	return encodeElementHeader(w, tag.SequenceDelimitationItem, "", 0)
}

func writeSequenceItem(w *dicomio.Writer, t tag.Tag, values []*Element, vr string, vl uint32, opts writeOptSet) error {
	// Write out item header.
	if err := encodeElementHeader(w, tag.Item, "NA", tag.VLUndefinedLength); err != nil {
		return err
	}

	// Write out nested Dataset elements.
	for _, elem := range values {
		if err := writeElement(w, elem, opts); err != nil {
			return err
		}
	}

	// Write ItemDelimitationItem.
	return encodeElementHeader(w, tag.ItemDelimitationItem, "", 0)
}

func writeOtherWordString(w *dicomio.Writer, data []byte) error {
	if len(data)%2 != 0 {
		return ErrorOWRequiresEvenVL
	}
	return w.WriteBytes(data)
}

func writeOtherByteString(w *dicomio.Writer, data []byte) error {
	if err := w.WriteBytes(data); err != nil {
		return err
	}
	if len(data)%2 == 1 {
		if err := w.WriteByte(0); err != nil {
			return err
		}
	}
	return nil
}
