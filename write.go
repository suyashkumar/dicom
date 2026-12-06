package dicom

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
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
	writer    *dicomio.Writer
	optSet    *writeOptSet
	headerBuf [12]byte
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

	err := writeFileHeader(w.writer, &w.headerBuf, &ds, metaElems, *w.optSet)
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
			err = writeElement(w.writer, &w.headerBuf, elem, *w.optSet)
			if err != nil {
				return err
			}
		}
	}

	return nil
}

// WriteElement writes a single DICOM element to a Writer.
func (w *Writer) WriteElement(e *Element) error {
	return writeElement(w.writer, &w.headerBuf, e, *w.optSet)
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
	if bw != nil {
		if flushErr := bw.Flush(); err == nil {
			err = flushErr
		}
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

func writeFileHeader(w *dicomio.Writer, hdrBuf *[12]byte, ds *Dataset, metaElems []*Element, opts writeOptSet) error {
	// File headers are always written in littleEndian explicit
	w.SetTransferSyntax(binary.LittleEndian, false)

	metaBytes := &bytes.Buffer{}
	subWriter := dicomio.NewWriter(metaBytes, binary.LittleEndian, false)
	tagsUsed := make(map[tag.Tag]bool)
	tagsUsed[tag.FileMetaInformationGroupLength] = true

	err := writeMetaElem(subWriter, hdrBuf, tag.FileMetaInformationVersion, ds, &tagsUsed, opts)
	if err != nil && !errors.Is(err, ErrorElementNotFound) {
		return err
	}
	err = writeMetaElem(subWriter, hdrBuf, tag.MediaStorageSOPClassUID, ds, &tagsUsed, opts)
	if err != nil && !errors.Is(err, ErrorElementNotFound) {
		return err
	}
	err = writeMetaElem(subWriter, hdrBuf, tag.MediaStorageSOPInstanceUID, ds, &tagsUsed, opts)
	if err != nil && !errors.Is(err, ErrorElementNotFound) {
		return err
	}

	if !opts.skipWritingTransferSyntaxForTests {
		err = writeMetaElem(subWriter, hdrBuf, tag.TransferSyntaxUID, ds, &tagsUsed, opts)

		if errors.Is(err, ErrorElementNotFound) && opts.defaultMissingTransferSyntax {
			// Write the default transfer syntax
			if err = writeElement(subWriter, hdrBuf, mustNewElement(tag.TransferSyntaxUID, []string{uid.ImplicitVRLittleEndian}), opts); err != nil {
				return err
			}
		} else if errors.Is(err, ErrorElementNotFound) && opts.overrideMissingTransferSyntaxUID != "" {
			// Write the override transfer syntax
			if err = writeElement(subWriter, hdrBuf, mustNewElement(tag.TransferSyntaxUID, []string{opts.overrideMissingTransferSyntaxUID}), opts); err != nil {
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
				err = writeElement(subWriter, hdrBuf, elem, opts)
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

	err = writeElement(w, hdrBuf, lengthElem, opts)
	if err != nil {
		return err
	}
	err = w.WriteBytes(metaBytes.Bytes())
	if err != nil {
		return err
	}

	return nil
}

func getStrings(v Value) []string {
	if sv, ok := v.(*stringsValue); ok {
		return sv.value
	}
	return MustGetStrings(v)
}

func getBytes(v Value) []byte {
	if bv, ok := v.(*bytesValue); ok {
		return bv.value
	}
	return MustGetBytes(v)
}

func getInts(v Value) []int {
	if iv, ok := v.(*intsValue); ok {
		return iv.value
	}
	return MustGetInts(v)
}

func getFloats(v Value) []float64 {
	if fv, ok := v.(*floatsValue); ok {
		return fv.value
	}
	return MustGetFloats(v)
}

func getPixelDataInfoPtr(v Value) *PixelDataInfo {
	if pv, ok := v.(*pixelDataValue); ok {
		return &pv.PixelDataInfo
	}
	info := MustGetPixelDataInfo(v)
	return &info
}

func getSequences(v Value) []*SequenceItemValue {
	if sv, ok := v.(*sequencesValue); ok {
		return sv.value
	}
	return v.GetValue().([]*SequenceItemValue)
}

func getSequenceItem(v Value) []*Element {
	if sv, ok := v.(*SequenceItemValue); ok {
		return sv.elements
	}
	return v.GetValue().([]*Element)
}

func writeElement(w *dicomio.Writer, hdrBuf *[12]byte, elem *Element, opts writeOptSet) error {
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
		return encodeElementHeaderBuf(w, hdrBuf, elem.Tag, vr, elem.ValueLength)
	}

	valueType := elem.Value.ValueType()
	if elem.ValueLength == tag.VLUndefinedLength && valueType <= 2 { // strings, bytes or ints
		return fmt.Errorf("encoding undefined-length element not yet supported: %v", elem.Tag)
	}

	switch valueType {
	case Strings:
		values := getStrings(elem.Value)
		length := uint32(stringsEncodedLen(values))
		if err := encodeElementHeaderBuf(w, hdrBuf, elem.Tag, vr, length); err != nil {
			return err
		}
		return writeStrings(w, values, vr)

	case Bytes:
		values := getBytes(elem.Value)
		var length uint32
		switch vr {
		case vrraw.OtherWord, vrraw.Unknown:
			if len(values)%2 != 0 {
				return ErrorOWRequiresEvenVL
			}
			length = uint32(len(values))
		case vrraw.OtherByte:
			length = uint32(len(values))
			if length%2 == 1 {
				length++
			}
		default:
			return ErrorMismatchValueTypeAndVR
		}
		if err := encodeElementHeaderBuf(w, hdrBuf, elem.Tag, vr, length); err != nil {
			return err
		}
		return writeBytes(w, values, vr)

	case Ints:
		values := getInts(elem.Value)
		var length uint32
		switch vr {
		case vrraw.UnsignedShort, vrraw.SignedShort, vrraw.AttributeTag:
			length = uint32(len(values) * 2)
		case vrraw.UnsignedLong, vrraw.SignedLong:
			length = uint32(len(values) * 4)
		default:
			if len(values) > 0 {
				return ErrorMismatchValueTypeAndVR
			}
		}
		if err := encodeElementHeaderBuf(w, hdrBuf, elem.Tag, vr, length); err != nil {
			return err
		}
		return writeInts(w, values, vr)

	case Floats:
		values := getFloats(elem.Value)
		var length uint32
		if elem.ValueLength == tag.VLUndefinedLength {
			length = tag.VLUndefinedLength
		} else {
			switch vr {
			case vrraw.FloatingPointSingle:
				length = uint32(len(values) * 4)
			case vrraw.FloatingPointDouble:
				length = uint32(len(values) * 8)
			}
		}
		if err := encodeElementHeaderBuf(w, hdrBuf, elem.Tag, vr, length); err != nil {
			return err
		}
		return writeFloatsSlice(w, values, vr)

	case PixelData:
		image := getPixelDataInfoPtr(elem.Value)
		if elem.ValueLength == tag.VLUndefinedLength {
			if err := validateEncapsulatedPixelData(image); err != nil {
				return err
			}
			if err := encodeElementHeaderBuf(w, hdrBuf, elem.Tag, vr, tag.VLUndefinedLength); err != nil {
				return err
			}
			return writeEncapsulatedPixelData(w, hdrBuf, image)
		}
		length, err := validateAndComputeNativePixelDataLength(image)
		if err != nil {
			return err
		}
		if err := encodeElementHeaderBuf(w, hdrBuf, elem.Tag, vr, length); err != nil {
			return err
		}
		return writeNativePixelData(w, image)

	case Sequences:
		items := getSequences(elem.Value)
		if vr == vrraw.Sequence || elem.ValueLength == tag.VLUndefinedLength {
			if err := encodeElementHeaderBuf(w, hdrBuf, elem.Tag, vr, tag.VLUndefinedLength); err != nil {
				return err
			}
			return writeSequence(w, hdrBuf, elem.Tag, items, vr, tag.VLUndefinedLength, opts)
		}
		// Defined-length non-SQ sequence (e.g. UN with defined VL): buffer to compute exact length.
		var valueData bytes.Buffer
		bo, implicit := w.GetTransferSyntax()
		subWriter := dicomio.NewWriter(&valueData, bo, implicit)
		if err := writeSequence(subWriter, hdrBuf, elem.Tag, items, vr, elem.ValueLength, opts); err != nil {
			return err
		}
		if err := encodeElementHeaderBuf(w, hdrBuf, elem.Tag, vr, uint32(valueData.Len())); err != nil {
			return err
		}
		return w.WriteBytes(valueData.Bytes())

	case SequenceItem:
		elems := getSequenceItem(elem.Value)
		if elem.ValueLength == tag.VLUndefinedLength {
			if err := encodeElementHeaderBuf(w, hdrBuf, elem.Tag, vr, tag.VLUndefinedLength); err != nil {
				return err
			}
			return writeSequenceItem(w, hdrBuf, elem.Tag, elems, vr, tag.VLUndefinedLength, opts)
		}
		var valueData bytes.Buffer
		bo, implicit := w.GetTransferSyntax()
		subWriter := dicomio.NewWriter(&valueData, bo, implicit)
		if err := writeSequenceItem(subWriter, hdrBuf, elem.Tag, elems, vr, elem.ValueLength, opts); err != nil {
			return err
		}
		if err := encodeElementHeaderBuf(w, hdrBuf, elem.Tag, vr, uint32(valueData.Len())); err != nil {
			return err
		}
		return w.WriteBytes(valueData.Bytes())

	default:
		return fmt.Errorf("ValueType not supported")
	}
}

func writeMetaElem(w *dicomio.Writer, hdrBuf *[12]byte, t tag.Tag, ds *Dataset, tagsUsed *map[tag.Tag]bool, optSet writeOptSet) error {
	elem, err := ds.FindElementByTag(t)
	if err != nil {
		return err
	}
	if elem.Tag == tag.TransferSyntaxUID && getStrings(elem.Value)[0] == uid.DeflatedExplicitVRLittleEndian {
		return errorDeflatedTransferSyntaxUnsupported
	}
	err = writeElement(w, hdrBuf, elem, optSet)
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

func writeRawItem(w *dicomio.Writer, hdrBuf *[12]byte, data []byte) error {
	length := uint32(len(data))
	if err := encodeElementHeaderBuf(w, hdrBuf, tag.Item, "NA", length); err != nil {
		return err
	}
	return w.WriteBytes(data)
}

func writeBasicOffsetTable(w *dicomio.Writer, hdrBuf *[12]byte, offsets []uint32) error {
	length := uint32(len(offsets) * 4)
	if err := encodeElementHeaderBuf(w, hdrBuf, tag.Item, "NA", length); err != nil {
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
	var buf [12]byte
	return encodeElementHeaderBuf(w, &buf, t, vr, vl)
}

func encodeElementHeaderBuf(w *dicomio.Writer, buf *[12]byte, t tag.Tag, vr string, vl uint32) error {
	if vl%2 != 0 && vl != tag.VLUndefinedLength {
		return fmt.Errorf("ERROR dicomio.writeTag: Value Length must be even, but for Tag=%v, ValueLength=%v",
			tag.DebugString(t), vl)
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

	bo, implicit := w.GetTransferSyntax()
	if t.Group == tag.GroupSeqItem {
		implicit = true
	}

	if implicit {
		bo.PutUint16(buf[0:2], t.Group)
		bo.PutUint16(buf[2:4], t.Element)
		bo.PutUint32(buf[4:8], vl)
		return w.WriteBytes(buf[:8])
	}

	// Explicit VR
	if len(vr) == 2 {
		bo.PutUint16(buf[0:2], t.Group)
		bo.PutUint16(buf[2:4], t.Element)
		buf[4] = vr[0]
		buf[5] = vr[1]
		switch vr {
		case "NA", vrraw.OtherByte, vrraw.OtherDouble, vrraw.OtherFloat,
			vrraw.OtherLong, vrraw.OtherWord, vrraw.Sequence, vrraw.Unknown,
			vrraw.UnlimitedCharacters, vrraw.UniversalResourceIdentifier,
			vrraw.UnlimitedText:
			buf[6] = 0
			buf[7] = 0
			bo.PutUint32(buf[8:12], vl)
			return w.WriteBytes(buf[:12])
		default:
			bo.PutUint16(buf[6:8], uint16(vl))
			return w.WriteBytes(buf[:8])
		}
	}

	// Fallback when explicit VR has non-2 length (only reachable for VLUndefinedLength or delimiters).
	if err := w.WriteUInt16(t.Group); err != nil {
		return err
	}
	if err := w.WriteUInt16(t.Element); err != nil {
		return err
	}
	if err := w.WriteString(vr); err != nil {
		return err
	}
	return w.WriteUInt16(uint16(vl))
}

func stringsEncodedLen(values []string) int {
	if len(values) == 0 {
		return 0
	}
	totalLen := len(values) - 1
	for _, substr := range values {
		totalLen += len(substr)
	}
	if totalLen%2 == 1 {
		totalLen++
	}
	return totalLen
}

func writeStrings(w *dicomio.Writer, values []string, vr string) error {
	totalLen := 0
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
		totalLen += len(substr)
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
	var err error
	switch vr {
	case vrraw.OtherWord, vrraw.Unknown:
		err = writeOtherWordString(w, values)
	case vrraw.OtherByte:
		err = writeOtherByteString(w, values)
	default:
		return ErrorMismatchValueTypeAndVR
	}
	if err != nil {
		return err
	}
	return nil
}

func writeInts(w *dicomio.Writer, values []int, vr string) error {
	if len(values) == 0 {
		return nil
	}
	switch vr {
	// TODO(suyashkumar): consider additional validation of VR=AT elements.
	case vrraw.UnsignedShort, vrraw.SignedShort, vrraw.AttributeTag:
		for _, value := range values {
			if err := w.WriteUInt16(uint16(value)); err != nil {
				return err
			}
		}
	case vrraw.UnsignedLong, vrraw.SignedLong:
		for _, value := range values {
			if err := w.WriteUInt32(uint32(value)); err != nil {
				return err
			}
		}
	default:
		return ErrorMismatchValueTypeAndVR
	}
	return nil
}

func writeFloats(w *dicomio.Writer, v Value, vr string) error {
	if v.ValueType() != Floats {
		return ErrorUnexpectedValueType
	}
	return writeFloatsSlice(w, getFloats(v), vr)
}

func writeFloatsSlice(w *dicomio.Writer, floats []float64, vr string) error {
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

func nativeFrameUint8(f frame.INativeFrame) ([]uint8, bool) {
	if nf, ok := f.(*frame.NativeFrame[uint8]); ok {
		return nf.RawData, true
	}
	s, ok := f.RawDataSlice().([]uint8)
	return s, ok
}

func nativeFrameUint16(f frame.INativeFrame) ([]uint16, bool) {
	if nf, ok := f.(*frame.NativeFrame[uint16]); ok {
		return nf.RawData, true
	}
	s, ok := f.RawDataSlice().([]uint16)
	return s, ok
}

func nativeFrameUint32(f frame.INativeFrame) ([]uint32, bool) {
	if nf, ok := f.(*frame.NativeFrame[uint32]); ok {
		return nf.RawData, true
	}
	s, ok := f.RawDataSlice().([]uint32)
	return s, ok
}

func validateEncapsulatedPixelData(image *PixelDataInfo) error {
	for i, fr := range image.Frames {
		if fr == nil {
			return fmt.Errorf("encapsulated frame %d is nil", i)
		}
		if len(fr.EncapsulatedData.Data)%2 != 0 {
			return fmt.Errorf("ERROR dicomio.writeTag: Value Length must be even, but for Tag=%v, ValueLength=%v",
				tag.DebugString(tag.Item), uint32(len(fr.EncapsulatedData.Data)))
		}
	}
	return nil
}

func validateAndComputeNativePixelDataLength(image *PixelDataInfo) (uint32, error) {
	if image.IntentionallySkipped {
		return 0, nil
	}
	if image.IntentionallyUnprocessed {
		if uint64(len(image.UnprocessedValueData)) >= uint64(tag.VLUndefinedLength) {
			return 0, fmt.Errorf("unprocessed pixel data length %d exceeds maximum uint32 VL", len(image.UnprocessedValueData))
		}
		return uint32(len(image.UnprocessedValueData)), nil
	}
	numFrames := len(image.Frames)
	if numFrames == 0 {
		return 0, nil
	}
	if image.Frames[0] == nil || image.Frames[0].NativeData == nil {
		return 0, fmt.Errorf("native frame 0 has nil NativeData")
	}
	rows := image.Frames[0].NativeData.Rows()
	cols := image.Frames[0].NativeData.Cols()
	if rows < 0 || cols < 0 {
		return 0, fmt.Errorf("invalid frame dimensions: rows=%d cols=%d", rows, cols)
	}
	numPixels64 := uint64(rows) * uint64(cols)
	if numPixels64 > math.MaxInt {
		return 0, fmt.Errorf("frame pixel count overflow: rows=%d cols=%d", rows, cols)
	}

	var rawBytes uint64
	for frameIdx, fr := range image.Frames {
		if fr == nil || fr.NativeData == nil {
			return 0, fmt.Errorf("native frame %d has nil NativeData", frameIdx)
		}
		currFrameData := fr.NativeData
		spp := currFrameData.SamplesPerPixel()
		if spp < 0 {
			return 0, fmt.Errorf("native frame %d has invalid SamplesPerPixel: %d", frameIdx, spp)
		}
		expectedSamples64 := numPixels64 * uint64(spp)
		if expectedSamples64 > math.MaxInt {
			return 0, fmt.Errorf("native frame %d sample count overflow", frameIdx)
		}
		expectedSamples := int(expectedSamples64)

		switch currFrameData.BitsPerSample() {
		case 8:
			rawSlice, ok := nativeFrameUint8(currFrameData)
			if !ok {
				return 0, fmt.Errorf("got frame with bitsAllocated=8 but can't assert RawDataSlice to []uint8")
			}
			if len(rawSlice) < expectedSamples {
				return 0, fmt.Errorf("native frame %d has %d samples, expected at least %d", frameIdx, len(rawSlice), expectedSamples)
			}
			rawBytes += expectedSamples64
		case 16:
			rawSlice, ok := nativeFrameUint16(currFrameData)
			if !ok {
				return 0, fmt.Errorf("got frame with bitsAllocated=16 but can't assert RawDataSlice to []uint16")
			}
			if len(rawSlice) < expectedSamples {
				return 0, fmt.Errorf("native frame %d has %d samples, expected at least %d", frameIdx, len(rawSlice), expectedSamples)
			}
			rawBytes += expectedSamples64 * 2
		case 32:
			rawSlice, ok := nativeFrameUint32(currFrameData)
			if !ok {
				return 0, fmt.Errorf("got frame with bitsAllocated=32 but can't assert RawDataSlice to []uint32")
			}
			if len(rawSlice) < expectedSamples {
				return 0, fmt.Errorf("native frame %d has %d samples, expected at least %d", frameIdx, len(rawSlice), expectedSamples)
			}
			rawBytes += expectedSamples64 * 4
		default:
			return 0, ErrorUnsupportedBitsPerSample
		}
	}

	// If the byte length is not even, 1 padding byte will be appended.
	// https://dicom.nema.org/medical/dicom/current/output/html/part05.html#sect_8.1.1
	totalBytes := rawBytes
	if totalBytes%2 != 0 {
		totalBytes++
	}
	if totalBytes >= uint64(tag.VLUndefinedLength) {
		return 0, fmt.Errorf("native pixel data length %d exceeds maximum uint32 VL", totalBytes)
	}
	return uint32(totalBytes), nil
}

func writeEncapsulatedPixelData(w *dicomio.Writer, hdrBuf *[12]byte, image *PixelDataInfo) error {
	if err := writeBasicOffsetTable(w, hdrBuf, image.Offsets); err != nil {
		return err
	}
	for _, fr := range image.Frames {
		if err := writeRawItem(w, hdrBuf, fr.EncapsulatedData.Data); err != nil {
			return err
		}
	}
	return encodeElementHeaderBuf(w, hdrBuf, tag.SequenceDelimitationItem, "", 0)
}

func writeNativePixelData(w *dicomio.Writer, image *PixelDataInfo) error {
	if image.IntentionallySkipped {
		return nil
	}
	// For now, IntentionallyUnprocessed will only happen for Native
	// PixelData.
	if image.IntentionallyUnprocessed {
		return w.WriteBytes(image.UnprocessedValueData)
	}
	numFrames := len(image.Frames)
	if numFrames == 0 {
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

	var rawBytes uint64
	for frameIdx := 0; frameIdx < numFrames; frameIdx++ {
		currFrameData := image.Frames[frameIdx].NativeData
		expectedSamples := numPixels * currFrameData.SamplesPerPixel()
		switch currFrameData.BitsPerSample() {
		case 8:
			rawSlice, ok := nativeFrameUint8(currFrameData)
			if !ok {
				return fmt.Errorf("got frame with bitsAllocated=8 but can't assert RawDataSlice to []uint8")
			}
			if len(rawSlice) < expectedSamples {
				return fmt.Errorf("native frame %d has %d samples, expected at least %d", frameIdx, len(rawSlice), expectedSamples)
			}
			if expectedSamples > 0 {
				if err := w.WriteBytes(rawSlice[:expectedSamples]); err != nil {
					return err
				}
			}
			rawBytes += uint64(expectedSamples)

		case 16:
			rawSlice, ok := nativeFrameUint16(currFrameData)
			if !ok {
				return fmt.Errorf("got frame with bitsAllocated=16 but can't assert RawDataSlice to []uint16")
			}
			if len(rawSlice) < expectedSamples {
				return fmt.Errorf("native frame %d has %d samples, expected at least %d", frameIdx, len(rawSlice), expectedSamples)
			}
			if expectedSamples > 0 {
				if chunkPtr == nil {
					chunkPtr = pixelChunkPool.Get().(*[pixelChunkSize]byte)
				}
				const maxSamples16 = pixelChunkSize / 2
				for off := 0; off < expectedSamples; off += maxSamples16 {
					end := off + maxSamples16
					if end > expectedSamples {
						end = expectedSamples
					}
					src := rawSlice[off:end]
					dst := chunkPtr[:len(src)*2]
					if bo == binary.LittleEndian {
						for i, v := range src {
							binary.LittleEndian.PutUint16(dst[i*2:], v)
						}
					} else if bo == binary.BigEndian {
						for i, v := range src {
							binary.BigEndian.PutUint16(dst[i*2:], v)
						}
					} else {
						for i, v := range src {
							bo.PutUint16(dst[i*2:], v)
						}
					}
					if err := w.WriteBytes(dst); err != nil {
						return err
					}
				}
			}
			rawBytes += uint64(expectedSamples) * 2

		case 32:
			rawSlice, ok := nativeFrameUint32(currFrameData)
			if !ok {
				return fmt.Errorf("got frame with bitsAllocated=32 but can't assert RawDataSlice to []uint32")
			}
			if len(rawSlice) < expectedSamples {
				return fmt.Errorf("native frame %d has %d samples, expected at least %d", frameIdx, len(rawSlice), expectedSamples)
			}
			if expectedSamples > 0 {
				if chunkPtr == nil {
					chunkPtr = pixelChunkPool.Get().(*[pixelChunkSize]byte)
				}
				const maxSamples32 = pixelChunkSize / 4
				for off := 0; off < expectedSamples; off += maxSamples32 {
					end := off + maxSamples32
					if end > expectedSamples {
						end = expectedSamples
					}
					src := rawSlice[off:end]
					dst := chunkPtr[:len(src)*4]
					if bo == binary.LittleEndian {
						for i, v := range src {
							binary.LittleEndian.PutUint32(dst[i*4:], v)
						}
					} else if bo == binary.BigEndian {
						for i, v := range src {
							binary.BigEndian.PutUint32(dst[i*4:], v)
						}
					} else {
						for i, v := range src {
							bo.PutUint32(dst[i*4:], v)
						}
					}
					if err := w.WriteBytes(dst); err != nil {
						return err
					}
				}
			}
			rawBytes += uint64(expectedSamples) * 4

		default:
			return ErrorUnsupportedBitsPerSample
		}
	}

	// If the byte length is not even, append 1 padding byte to make it even.
	// https://dicom.nema.org/medical/dicom/current/output/html/part05.html#sect_8.1.1
	if rawBytes%2 != 0 {
		if err := w.WriteByte(0); err != nil {
			return err
		}
	}
	return nil
}

func writePixelData(w *dicomio.Writer, t tag.Tag, value Value, vr string, vl uint32) error {
	image := getPixelDataInfoPtr(value)

	if vl == tag.VLUndefinedLength {
		if err := validateEncapsulatedPixelData(image); err != nil {
			return err
		}
		var hdrBuf [12]byte
		return writeEncapsulatedPixelData(w, &hdrBuf, image)
	}
	if _, err := validateAndComputeNativePixelDataLength(image); err != nil {
		return err
	}
	return writeNativePixelData(w, image)
}

func writeSequence(w *dicomio.Writer, hdrBuf *[12]byte, t tag.Tag, values []*SequenceItemValue, vr string, vl uint32, opts writeOptSet) error {
	// We always write out sequences using the undefined length encoding.
	// Note: we currently don't validate that the length of the sequence matches
	// the VL if it's not undefined VL.
	// More details about the sequence structure can be found at:
	// https://dicom.nema.org/medical/dicom/current/output/chtml/part05/sect_7.5.html

	// Write out the items.
	for _, seqItem := range values {
		if err := writeSequenceItem(w, hdrBuf, t, seqItem.elements, vr, vl, opts); err != nil {
			return err
		}
	}

	// Write Sequence Delimitation Item (group 0xfffe is always implicit VR).
	return encodeElementHeaderBuf(w, hdrBuf, tag.SequenceDelimitationItem, "", 0)
}

func writeSequenceItem(w *dicomio.Writer, hdrBuf *[12]byte, t tag.Tag, values []*Element, vr string, vl uint32, opts writeOptSet) error {
	// Write out item header.
	if err := encodeElementHeaderBuf(w, hdrBuf, tag.Item, "NA", tag.VLUndefinedLength); err != nil {
		return err
	}

	// Write out nested Dataset elements.
	for _, elem := range values {
		if err := writeElement(w, hdrBuf, elem, opts); err != nil {
			return err
		}
	}

	// Write ItemDelimitationItem.
	return encodeElementHeaderBuf(w, hdrBuf, tag.ItemDelimitationItem, "", 0)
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
