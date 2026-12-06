package dicom

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"log"
	"math"
	"math/bits"
	"strconv"
	"strings"
	"unicode"

	"github.com/suyashkumar/dicom/pkg/debug"
	"github.com/suyashkumar/dicom/pkg/vrraw"

	"github.com/suyashkumar/dicom/pkg/dicomio"
	"github.com/suyashkumar/dicom/pkg/frame"
	"github.com/suyashkumar/dicom/pkg/tag"
)

var (
	// ErrorOWRequiresEvenVL indicates that an element with VR=OW had a not even
	// value length which is not allowed.
	ErrorOWRequiresEvenVL = errors.New("vr of OW requires even value length")
	// ErrorUnsupportedVR indicates that this VR is not supported.
	ErrorUnsupportedVR = errors.New("unsupported VR")
	// ErrorUnsupportedBitsAllocated indicates that the BitsAllocated in the
	// NativeFrame PixelData is unsupported. In this situation, the rest of the
	// dataset returned is still valid.
	ErrorUnsupportedBitsAllocated     = errors.New("unsupported BitsAllocated")
	errorUnableToParseFloat           = errors.New("unable to parse float type")
	ErrorExpectedEvenLength           = errors.New("field length is not even, in violation of DICOM spec")
	ErrorExpectedDefinedLength        = errors.New("unable to read field of undefined length")
	ErrorExpectedSequenceDelimitation = errors.New("expected to find sequence delimitation item (fffe,e0dd)")
)

// reader is responsible for mid-level dicom parsing capabilities, like
// reading tags, VRs, and elements from the low-level *dicomio.Reader dicom data.
// TODO(suyashkumar): consider revisiting naming of this struct "reader" as it
// interplays with the rawReader *dicomio.Reader. We could consider combining
// them, or embedding the *dicomio.Reader struct into reader.
type reader struct {
	rawReader *dicomio.Reader
	opts      parseOptSet
}

func (r *reader) readTag() (*tag.Tag, error) {
	group, gerr := r.rawReader.ReadUInt16()
	element, eerr := r.rawReader.ReadUInt16()

	if gerr == nil && eerr == nil {
		return &tag.Tag{Group: group, Element: element}, nil
	}

	return nil, fmt.Errorf("error reading tag: %w", errors.Join(gerr, eerr))
}

// TODO: Parsed VR should be an enum. Will require refactors of tag pkg.
func (r *reader) readVR(isImplicit bool, t tag.Tag) (string, error) {
	if isImplicit {
		if entry, err := tag.Find(t); err == nil {
			switch entry.Tag {
			case tag.PixelData, tag.OverlayData:
				// OW takes priority in these cases. See notes at:
				// 1. https://dicom.nema.org/medical/dicom/2024a/output/html/part05.html#sect_8.1.2
				// 2. https://dicom.nema.org/medical/dicom/2024a/output/html/part05.html#sect_8.2
				return "OW", nil
			default:
				return entry.VRs[0], nil
			}
		}
		return tag.UnknownVR, nil
	}

	// Explicit Transfer Syntax, read 2 byte VR:
	return r.rawReader.ReadString(2)

}

func (r *reader) readVL(isImplicit bool, t tag.Tag, vr string) (uint32, error) {
	if isImplicit {
		return r.rawReader.ReadUInt32()
	}

	// Explicit Transfer Syntax
	// More details here: https://dicom.nema.org/medical/dicom/current/output/html/part05.html#sect_7.1.2
	switch vr {
	// TODO: Parsed VR should be an enum. Will require refactors of tag pkg.
	case "NA", vrraw.OtherByte, vrraw.OtherDouble, vrraw.OtherFloat,
		vrraw.OtherLong, vrraw.OtherWord, vrraw.Sequence, vrraw.Unknown,
		vrraw.UnlimitedCharacters, vrraw.UniversalResourceIdentifier,
		vrraw.UnlimitedText:
		_ = r.rawReader.Skip(2) // ignore two reserved bytes (0000H)
		vl, err := r.rawReader.ReadUInt32()
		if err != nil {
			return 0, err
		}

		if vl == tag.VLUndefinedLength &&
			(vr == vrraw.UnlimitedCharacters ||
				vr == vrraw.UniversalResourceIdentifier ||
				vr == vrraw.UnlimitedText) {
			return 0, errors.New("UC, UR and UT may not have an Undefined Length, i.e.,a Value Length of FFFFFFFFH")
		}
		return vl, nil
	default:
		vl16, err := r.rawReader.ReadUInt16()
		if err != nil {
			return 0, err
		}
		vl := uint32(vl16)
		// Rectify Undefined Length VL
		if vl == 0xffff {
			vl = tag.VLUndefinedLength
		}
		return vl, nil
	}
}

func (r *reader) readValue(t tag.Tag, vr string, vl uint32, isImplicit bool, d *Dataset, fc chan<- *frame.Frame) (Value, error) {
	vrkind := tag.GetVRKind(t, vr)
	// TODO: if we keep consistent function signature, consider a static map of VR to func?
	switch vrkind {
	case tag.VRBytes:
		if vl == tag.VLUndefinedLength {
			return r.readUndefinedLengthByteValue()
		}
		return r.readBytes(t, vr, vl)
	case tag.VRString:
		return r.readString(t, vr, vl)
	case tag.VRDate:
		return r.readDate(t, vr, vl)
	case tag.VRUInt16List, tag.VRUInt32List, tag.VRInt16List, tag.VRInt32List, tag.VRTagList:
		return r.readInt(t, vr, vl)
	case tag.VRSequence:
		return r.readSequence(t, vr, vl, d)
	case tag.VRItem:
		return r.readSequenceItem(t, vr, vl, d)
	case tag.VRPixelData:
		return r.readPixelData(vl, d, fc)
	case tag.VRFloat32List, tag.VRFloat64List:
		return r.readFloat(t, vr, vl)
	// More details on how we treat Unknown VRs can be found at
	// https://github.com/suyashkumar/dicom/issues/220
	// and
	// https://github.com/suyashkumar/dicom/issues/231.
	// TODO(suyashkumar): consider replacing UN VRs with SQ earlier on if they
	// meet this criteria, so users of the Dataset can interact with it
	// correctly.
	case tag.VRUnknown:
		if vl == tag.VLUndefinedLength {
			return r.readSequence(t, vr, vl, d)
		}
		return r.readBytes(t, vr, vl)
	default:
		return r.readString(t, vr, vl)
	}
}

// readUndefinedLengthByteValue reads a value of type OB or OW of undefined length.
// see https://github.com/suyashkumar/dicom/issues/349 for details.
// pixel data should not use this and instead use readPixelData.
func (r *reader) readUndefinedLengthByteValue() (Value, error) {
	var allData []byte
	foundDelimeter := false

	for !r.rawReader.IsLimitExhausted() {
		data, terminated, err := r.readRawItem(false)
		if err != nil {
			return nil, fmt.Errorf("error reading undefined byte value: %w", err)
		}

		if terminated {
			foundDelimeter = true
			break
		}

		allData = append(allData, data...)
	}

	if !foundDelimeter {
		return nil, ErrorExpectedSequenceDelimitation
	}

	return &bytesValue{value: allData}, nil
}

// readHeader reads the DICOM magic header and group two metadata elements.
// This should only be called once per DICOM at the start of parsing.
func (r *reader) readHeader() ([]*Element, error) {
	// Check for Preamble (128 bytes) + magic word (4 bytes).
	data, err := r.rawReader.Peek(128 + 4)
	if err != nil {
		return nil, fmt.Errorf("error reading DICOM header preamble: %w", err)
	}
	if string(data[128:]) != magicWord {
		// If magic word is not at byte offset 128 this is a non-standard
		// non-compliant DICOM. We try to read this DICOM in a compatibility
		// mode, where we rewind to position 0 and blindly attempt to parse
		// a Dataset (and do not parse metadata in the usual way), which is
		// why we return nil error.
		return nil, nil
	}

	err = r.rawReader.Skip(128 + 4) // skip preamble + magic word
	if err != nil {
		return nil, err
	}

	// Must read metadata as LittleEndian explicit VR
	// Read the length of the metadata elements: (0002,0000) MetaElementGroupLength
	maybeMetaLen, err := r.readElement(nil, nil)
	if err != nil {
		return nil, fmt.Errorf("error reading DICOM header element: %w", err)
	}

	metaElems := []*Element{maybeMetaLen} // TODO: maybe set capacity to a reasonable initial size
	metaElementGroupLengthDefined := true
	if maybeMetaLen.Tag != tag.FileMetaInformationGroupLength || maybeMetaLen.Value.ValueType() != Ints {
		// MetaInformationGroupLength is not present or of the wrong value type.
		if !r.opts.allowMissingMetaElementGroupLength {
			return nil, ErrorMetaElementGroupLength
		}
		metaElementGroupLengthDefined = false
	}

	if metaElementGroupLengthDefined {
		metaLen := maybeMetaLen.Value.GetValue().([]int)[0]

		// Read the metadata elements
		err = r.rawReader.PushLimit(int64(metaLen))
		if err != nil {
			return nil, err
		}
		defer r.rawReader.PopLimit()
		for !r.rawReader.IsLimitExhausted() {
			elem, err := r.readElement(nil, nil)
			if err != nil {
				// TODO: see if we can skip over malformed elements somehow
				return nil, fmt.Errorf("error reading DICOM header element: %w", err)
			}
			metaElems = append(metaElems, elem)
		}
	} else {
		// We cannot use the limit functionality
		debug.Log("Proceeding without metadata group length")
		for {
			// Lets peek into the tag field until we get to end-of-header
			groupBytes, err := r.rawReader.Peek(2)
			if err != nil {
				return nil, ErrorMetaElementGroupLength
			}
			var group uint16
			buff := bytes.NewBuffer(groupBytes)
			if err := binary.Read(buff, binary.LittleEndian, &group); err != nil {
				return nil, err
			}
			debug.Logf("header-group: %v", group)
			// Only read group 2 data
			if group != 0x0002 {
				break
			}
			elem, err := r.readElement(nil, nil)
			if err != nil {
				// TODO: see if we can skip over malformed elements somehow
				return nil, fmt.Errorf("error reading DICOM header element (with no meta element group length defined): %w", err)
			}
			metaElems = append(metaElems, elem)
		}
	}
	return metaElems, nil
}

func (r *reader) readPixelData(vl uint32, d *Dataset, fc chan<- *frame.Frame) (Value,
	error) {
	if vl == tag.VLUndefinedLength {
		var image PixelDataInfo
		image.IsEncapsulated = true
		// The first Item in PixelData is the basic offset table. Skip this for now.
		// TODO: use basic offset table
		_, _, err := r.readRawItem(true /*shouldSkip*/)
		if err != nil {
			return nil, fmt.Errorf("readPixelData: error skipping basic offset table: %w", err)
		}

		for !r.rawReader.IsLimitExhausted() {
			data, endOfItems, err := r.readRawItem(r.opts.skipPixelData /*shouldSkip*/)
			if err != nil {
				break
			}

			if endOfItems {
				break
			}

			f := frame.Frame{
				Encapsulated: true,
				EncapsulatedData: frame.EncapsulatedFrame{
					Data: data,
				},
			}

			if fc != nil {
				fc <- &f
			}

			image.Frames = append(image.Frames, &f)
		}
		image.IntentionallySkipped = r.opts.skipPixelData
		return &pixelDataValue{PixelDataInfo: image}, nil
	}

	if r.opts.skipPixelData {
		// If we're here, it means the VL isn't undefined length, so we should
		// be able to safely skip the native PixelData.
		if err := r.rawReader.Skip(int64(vl)); err != nil {
			return nil, fmt.Errorf("readPixelData: skipPixelData option was set, and had error skipping PixelData: %w", err)
		}
		return &pixelDataValue{PixelDataInfo{IntentionallySkipped: true}}, nil
	}

	if r.opts.skipProcessingPixelDataValue {
		val := &pixelDataValue{PixelDataInfo{IntentionallyUnprocessed: true}}
		val.PixelDataInfo.UnprocessedValueData = make([]byte, vl)
		_, err := io.ReadFull(r.rawReader, val.PixelDataInfo.UnprocessedValueData)
		return val, err
	}

	// Assume we're reading NativeData data since we have a defined value length as per Part 5 Sec A.4 of DICOM spec.
	// We need Elements that have been already parsed (rows, cols, etc) to parse frames out of NativeData Pixel data
	if d == nil {
		return nil, errors.New("the Dataset context cannot be nil in order to read Native PixelData")
	}

	i, _, err := r.readNativeFrames(d, fc, vl)

	if err != nil {
		return nil, err
	}

	// TODO: avoid this copy
	return &pixelDataValue{PixelDataInfo: *i}, nil

}

// nativePixelChunkSize is the maximum temporary buffer size used when decoding
// multi-byte or packed native pixel data frames in chunks. Must be a multiple of 4.
const nativePixelChunkSize = 64 * 1024

func fillBufferSingleBitAllocated(pixelData []int, d *dicomio.Reader, chunkBuf []byte) error {
	debug.Logf("len of pixeldata: %d", len(pixelData))
	if len(pixelData)%8 > 0 {
		return errors.New("when bitsAllocated is 1, we can't read a number of samples that is not a multiple of 8")
	}

	totalBytes := len(pixelData) / 8
	if totalBytes == 0 {
		return nil
	}

	// Read in the 8 bits from each byte.
	// Always treat the data as LittleEndian encoded.
	// This is what pydicom appears to do, and I can't get Go to properly
	// write out bytes literals in BigEndian, even using binary.Write
	// (in order to test what BigEndian might look like). We should consider
	// revisiting this more closely, and see if the most significant bit tag
	// should be used to determine the read order here.
	dst := 0
	for remaining := totalBytes; remaining > 0; {
		n := min(remaining, len(chunkBuf))
		buf := chunkBuf[:n]
		if _, err := io.ReadFull(d, buf); err != nil {
			if dst > 0 && errors.Is(err, io.EOF) {
				return io.ErrUnexpectedEOF
			}
			return err
		}
		for _, cb := range buf {
			out := pixelData[dst : dst+8 : dst+8]
			out[0] = int((cb >> 7) & 1)
			out[1] = int((cb >> 6) & 1)
			out[2] = int((cb >> 5) & 1)
			out[3] = int((cb >> 4) & 1)
			out[4] = int((cb >> 3) & 1)
			out[5] = int((cb >> 2) & 1)
			out[6] = int((cb >> 1) & 1)
			out[7] = int(cb & 1)
			dst += 8
		}
		remaining -= n
	}

	return nil
}

func makeErrorPixelData(reader io.Reader, vl uint32, fc chan<- *frame.Frame, parseErr error) (*PixelDataInfo, error) {
	data := make([]byte, vl)
	_, err := io.ReadFull(reader, data)
	if err != nil {
		return nil, fmt.Errorf("makeErrorPixelData: read pixelData: %w", err)
	}

	f := frame.Frame{
		EncapsulatedData: frame.EncapsulatedFrame{
			Data: data,
		},
	}

	if fc != nil {
		fc <- &f
	}
	image := PixelDataInfo{
		ParseErr: parseErr,
		Frames:   []*frame.Frame{&f},
	}
	return &image, nil
}

// readNativeFrames reads NativeData frames from a Decoder based on already parsed pixel information
// that should be available in parsedData (elements like NumberOfFrames, rows, columns, etc)
func (r *reader) readNativeFrames(parsedData *Dataset, fc chan<- *frame.Frame, vl uint32) (pixelData *PixelDataInfo,
	bytesToRead int, err error) {
	// Parse information from previously parsed attributes that are needed to parse NativeData Frames:
	rows, err := parsedData.FindElementByTag(tag.Rows)
	if err != nil {
		return nil, 0, fmt.Errorf("readNativeFrames: error finding Rows tag: %w", err)
	}

	cols, err := parsedData.FindElementByTag(tag.Columns)
	if err != nil {
		return nil, 0, fmt.Errorf("readNativeFrames: error finding Columns tag: %w", err)
	}

	nof, err := parsedData.FindElementByTag(tag.NumberOfFrames)
	nFrames := 0
	if err == nil {
		// No error, so parse number of frames
		nFrames, err = strconv.Atoi(MustGetStrings(nof.Value)[0]) // odd that number of frames is encoded as a string...
		if err != nil {
			return nil, 0, fmt.Errorf("readNativeFrames: error converting NumberOfFrames from string to int: %w", err)
		}
	} else {
		// error fetching NumberOfFrames, so default to 1. TODO: revisit
		nFrames = 1
	}

	b, err := parsedData.FindElementByTag(tag.BitsAllocated)
	if err != nil {
		return nil, 0, fmt.Errorf("readNativeFrames: error finding BitsAllocated tag: %w", err)
	}
	bitsAllocated := MustGetInts(b.Value)[0]

	s, err := parsedData.FindElementByTag(tag.SamplesPerPixel)
	if err != nil {
		return nil, 0, fmt.Errorf("readNativeFrames: error finding SamplesPerPixel tag: %w", err)
	}
	samplesPerPixel := MustGetInts(s.Value)[0]

	numRows := MustGetInts(rows.Value)[0]
	numCols := MustGetInts(cols.Value)[0]
	if numRows < 0 || numCols < 0 || samplesPerPixel < 0 || nFrames < 0 || bitsAllocated < 0 {
		return nil, 0, fmt.Errorf("readNativeFrames: invalid negative pixel dimensions (rows=%d, cols=%d, samplesPerPixel=%d, nFrames=%d, bitsAllocated=%d)", numRows, numCols, samplesPerPixel, nFrames, bitsAllocated)
	}
	hi, pixelsPerFrameU := bits.Mul64(uint64(numRows), uint64(numCols))
	if hi != 0 || pixelsPerFrameU > math.MaxInt {
		return nil, 0, fmt.Errorf("readNativeFrames: pixel dimensions overflow (rows=%d, cols=%d)", numRows, numCols)
	}
	pixelsPerFrame := int(pixelsPerFrameU)
	hi, samplesPerFrameU := bits.Mul64(pixelsPerFrameU, uint64(samplesPerPixel))
	if hi != 0 || samplesPerFrameU > math.MaxInt {
		return nil, 0, fmt.Errorf("readNativeFrames: pixel dimensions overflow (rows=%d, cols=%d, samplesPerPixel=%d)", numRows, numCols, samplesPerPixel)
	}
	samplesPerFrame := int(samplesPerFrameU)

	debug.Logf("readNativeFrames:\nRows: %d\nCols:%d\nFrames::%d\nBitsAlloc:%d\nSamplesPerPixel:%d", numRows, numCols, nFrames, bitsAllocated, samplesPerPixel)

	var bytesPerFrameU uint64
	if bitsAllocated == 1 {
		bytesPerFrameU = samplesPerFrameU / 8
	} else {
		hi, bytesPerFrameU = bits.Mul64(uint64(bitsAllocated/8), samplesPerFrameU)
		if hi != 0 {
			return nil, 0, fmt.Errorf("readNativeFrames: byte length overflow (samplesPerFrame=%d, bitsAllocated=%d)", samplesPerFrame, bitsAllocated)
		}
	}
	hi, bytesToReadU := bits.Mul64(bytesPerFrameU, uint64(nFrames))
	if hi != 0 || bytesToReadU > math.MaxInt {
		return nil, 0, fmt.Errorf("readNativeFrames: byte length overflow (bytesPerFrame=%d, nFrames=%d)", bytesPerFrameU, nFrames)
	}
	bytesToRead = int(bytesToReadU)

	skipFinalPaddingByte := false
	if bytesToReadU != uint64(vl) {
		switch {
		case vl > 0 && bytesToReadU == uint64(vl-1) && vl%2 == 0:
			skipFinalPaddingByte = true
		case vl > 0 && bytesToReadU == uint64(vl-1) && vl%2 != 0:
			return nil, 0, fmt.Errorf("error when reading Native PixelData, got vl=%d, expected even VL: %w", vl, ErrorExpectedEvenLength)
		default:
			// calculated bytesToRead and actual VL mismatch
			if !r.opts.allowMismatchPixelDataLength {
				return nil, 0, fmt.Errorf("error when reading Native PixelData: expected_vl=%d actual_vl=%d %w", bytesToRead, vl, ErrorMismatchPixelDataLength)
			}
			image, err := makeErrorPixelData(r.rawReader, vl, fc, ErrorMismatchPixelDataLength)
			if err != nil {
				return nil, 0, fmt.Errorf("readNativeFrames: error making error pixel data: %w", err)
			}
			return image, int(vl), nil
		}
	}

	// Validate bitsAllocated and allocate a single reusable chunk buffer before
	// looping over frames so peak memory does not grow with frame size.
	var chunkBuf []byte
	if nFrames > 0 {
		switch bitsAllocated {
		case 1:
			if samplesPerFrame%8 != 0 {
				return nil, bytesToRead, errors.New("when bitsAllocated is 1, we can't read a number of samples that is not a multiple of 8")
			}
			if frameBytes := samplesPerFrame / 8; frameBytes > 0 {
				chunkBuf = make([]byte, min(frameBytes, nativePixelChunkSize))
			}
		case 8:
			// 8-bit frames read directly into nativeFrame.RawData.
		case 16:
			if samplesPerFrame > 0 {
				chunkBuf = make([]byte, min(samplesPerFrame, nativePixelChunkSize/2)*2)
			}
		case 32:
			if samplesPerFrame > 0 {
				chunkBuf = make([]byte, min(samplesPerFrame, nativePixelChunkSize/4)*4)
			}
		default:
			return nil, bytesToRead, fmt.Errorf("unsupported bitsAllocated, got: %v, %w", bitsAllocated, ErrorUnsupportedBitsAllocated)
		}
	}

	// Parse the pixels:
	image := PixelDataInfo{
		IsEncapsulated: false,
	}
	image.Frames = make([]*frame.Frame, nFrames)
	bo := r.rawReader.ByteOrder()
	for frameIdx := 0; frameIdx < nFrames; frameIdx++ {
		var currentFrame frame.Frame

		switch bitsAllocated {
		case 1:
			nativeFrame := frame.NewNativeFrame[int](bitsAllocated, numRows, numCols, pixelsPerFrame, samplesPerPixel)
			if err = fillBufferSingleBitAllocated(nativeFrame.RawData, r.rawReader, chunkBuf); err == nil {
				currentFrame = frame.Frame{
					Encapsulated: false,
					NativeData:   nativeFrame,
				}
			}
		case 8:
			currentFrame, err = readNativeFrameUint8(numRows, numCols, pixelsPerFrame, samplesPerPixel, r.rawReader)
		case 16:
			currentFrame, err = readNativeFrameUint16(numRows, numCols, pixelsPerFrame, samplesPerPixel, r.rawReader, bo, chunkBuf)
		case 32:
			currentFrame, err = readNativeFrameUint32(numRows, numCols, pixelsPerFrame, samplesPerPixel, r.rawReader, bo, chunkBuf)
		}
		if err != nil {
			if frameIdx > 0 && samplesPerFrame > 0 && errors.Is(err, io.EOF) {
				return nil, bytesToRead, fmt.Errorf("readNativeFrames: truncated before frame %d/%d: %w", frameIdx+1, nFrames, io.ErrUnexpectedEOF)
			}
			return nil, bytesToRead, err
		}
		image.Frames[frameIdx] = &currentFrame
		if fc != nil {
			fc <- &currentFrame // write the current frame to the frame channel
		}
	}
	if skipFinalPaddingByte {
		err := r.rawReader.Skip(1)
		if err != nil {
			return nil, bytesToRead, fmt.Errorf("error when reading Native PixelData: could not read padding byte, when one needed to be skipped: %w", err)
		}
		bytesToRead++
	}
	return &image, bytesToRead, nil
}

// readNativeFrameUint8 reads a single 8-bit NativeFrame[uint8] directly into RawData.
func readNativeFrameUint8(rows, cols, pixelsPerFrame, samplesPerPixel int, rawReader *dicomio.Reader) (frame.Frame, error) {
	nativeFrame := frame.NewNativeFrame[uint8](8, rows, cols, pixelsPerFrame, samplesPerPixel)
	if _, err := io.ReadFull(rawReader, nativeFrame.RawData); err != nil {
		return frame.Frame{}, fmt.Errorf("could not read uint8 from input: %w", err)
	}
	return frame.Frame{
		Encapsulated: false,
		NativeData:   nativeFrame,
	}, nil
}

// readNativeFrameUint16 reads a single 16-bit NativeFrame[uint16] in chunks using chunkBuf.
func readNativeFrameUint16(rows, cols, pixelsPerFrame, samplesPerPixel int, rawReader *dicomio.Reader, bo binary.ByteOrder, chunkBuf []byte) (frame.Frame, error) {
	nativeFrame := frame.NewNativeFrame[uint16](16, rows, cols, pixelsPerFrame, samplesPerPixel)
	dst := nativeFrame.RawData
	totalSamples := len(dst)
	if totalSamples == 0 {
		return frame.Frame{Encapsulated: false, NativeData: nativeFrame}, nil
	}

	maxChunkSamples := len(chunkBuf) / 2
	for offset := 0; offset < totalSamples; {
		chunkSamples := min(totalSamples-offset, maxChunkSamples)
		buf := chunkBuf[:chunkSamples*2]
		if _, err := io.ReadFull(rawReader, buf); err != nil {
			if offset > 0 && errors.Is(err, io.EOF) {
				err = io.ErrUnexpectedEOF
			}
			return frame.Frame{}, fmt.Errorf("could not read uint16 from input: %w", err)
		}
		out := dst[offset : offset+chunkSamples]
		buf = buf[:len(out)*2]
		if bo == binary.BigEndian {
			for i := range out {
				j := i * 2
				out[i] = binary.BigEndian.Uint16(buf[j : j+2])
			}
		} else {
			for i := range out {
				j := i * 2
				out[i] = binary.LittleEndian.Uint16(buf[j : j+2])
			}
		}
		offset += chunkSamples
	}

	return frame.Frame{
		Encapsulated: false,
		NativeData:   nativeFrame,
	}, nil
}

// readNativeFrameUint32 reads a single 32-bit NativeFrame[uint32] in chunks using chunkBuf.
func readNativeFrameUint32(rows, cols, pixelsPerFrame, samplesPerPixel int, rawReader *dicomio.Reader, bo binary.ByteOrder, chunkBuf []byte) (frame.Frame, error) {
	nativeFrame := frame.NewNativeFrame[uint32](32, rows, cols, pixelsPerFrame, samplesPerPixel)
	dst := nativeFrame.RawData
	totalSamples := len(dst)
	if totalSamples == 0 {
		return frame.Frame{Encapsulated: false, NativeData: nativeFrame}, nil
	}

	maxChunkSamples := len(chunkBuf) / 4
	for offset := 0; offset < totalSamples; {
		chunkSamples := min(totalSamples-offset, maxChunkSamples)
		buf := chunkBuf[:chunkSamples*4]
		if _, err := io.ReadFull(rawReader, buf); err != nil {
			if offset > 0 && errors.Is(err, io.EOF) {
				err = io.ErrUnexpectedEOF
			}
			return frame.Frame{}, fmt.Errorf("could not read uint32 from input: %w", err)
		}
		out := dst[offset : offset+chunkSamples]
		buf = buf[:len(out)*4]
		if bo == binary.BigEndian {
			for i := range out {
				j := i * 4
				out[i] = binary.BigEndian.Uint32(buf[j : j+4])
			}
		} else {
			for i := range out {
				j := i * 4
				out[i] = binary.LittleEndian.Uint32(buf[j : j+4])
			}
		}
		offset += chunkSamples
	}

	return frame.Frame{
		Encapsulated: false,
		NativeData:   nativeFrame,
	}, nil
}

// readSequence reads a sequence element (VR = SQ) that contains a subset of Items. Each item contains
// a set of Elements.
// See https://dicom.nema.org/medical/dicom/current/output/chtml/part05/sect_7.5.2.html#table_7.5-1
func (r *reader) readSequence(t tag.Tag, vr string, vl uint32, d *Dataset) (Value, error) {
	var sequences sequencesValue

	seqElements := &Dataset{}
	if vl == tag.VLUndefinedLength {
		for {
			subElement, err := r.readElement(seqElements, nil)
			if err != nil {
				// Stop reading due to error
				return nil, fmt.Errorf("readSequence: error reading subitem in a sequence: %w", err)
			}
			if subElement.Tag == tag.SequenceDelimitationItem {
				// Stop reading
				break
			}
			if subElement.Tag != tag.Item || subElement.Value.ValueType() != SequenceItem {
				// This is an error, should be an Item!
				// TODO: use error var
				log.Println("Tag is ", subElement.Tag)
				return nil, fmt.Errorf("readSequence: error, non item element found in sequence. got: %v", subElement)
			}

			// Append the Item element's dataset of elements to this Sequence's sequencesValue.
			sequences.value = append(sequences.value, subElement.Value.(*SequenceItemValue))
		}
	} else {
		// Sequence of elements for a total of VL bytes
		err := r.rawReader.PushLimit(int64(vl))
		if err != nil {
			return nil, err
		}
		for !r.rawReader.IsLimitExhausted() {
			subElement, err := r.readElement(seqElements, nil)
			if err != nil {
				// TODO: option to ignore errors parsing subelements?
				return nil, fmt.Errorf("readSequence: error reading subitem in a sequence: %w", err)
			}

			// Append the Item element's dataset of elements to this Sequence's sequencesValue.
			sequences.value = append(sequences.value, subElement.Value.(*SequenceItemValue))
		}
		r.rawReader.PopLimit()
	}

	return &sequences, nil
}

// readSequenceItem reads an item component of a sequence dicom element and returns an Element
// with a SequenceItem value.
func (r *reader) readSequenceItem(t tag.Tag, vr string, vl uint32, d *Dataset) (Value, error) {
	var sequenceItem SequenceItemValue

	// seqElements holds items read so far.
	// TODO: deduplicate with sequenceItem above
	seqElements := Dataset{}

	if vl == tag.VLUndefinedLength {
		for {
			subElem, err := r.readElement(&seqElements, nil)
			if err != nil {
				return nil, fmt.Errorf("readSequenceItem: error reading subitem in a sequence item: %w", err)
			}
			if subElem.Tag == tag.ItemDelimitationItem {
				break
			}

			sequenceItem.elements = append(sequenceItem.elements, subElem)
			seqElements.Elements = append(seqElements.Elements, subElem)
		}
	} else {
		err := r.rawReader.PushLimit(int64(vl))
		if err != nil {
			return nil, err
		}

		for !r.rawReader.IsLimitExhausted() {
			subElem, err := r.readElement(&seqElements, nil)
			if err != nil {
				return nil, fmt.Errorf("readSequenceItem: error reading subitem in a sequence item: %w", err)
			}

			sequenceItem.elements = append(sequenceItem.elements, subElem)
			seqElements.Elements = append(seqElements.Elements, subElem)
		}
		r.rawReader.PopLimit()
	}

	return &sequenceItem, nil
}

func (r *reader) readBytes(t tag.Tag, vr string, vl uint32) (Value, error) {
	if vl == tag.VLUndefinedLength {
		return nil, ErrorExpectedDefinedLength
	}

	// TODO: add special handling of PixelData
	if vr == vrraw.OtherByte || vr == vrraw.Unknown {
		data := make([]byte, vl)
		_, err := io.ReadFull(r.rawReader, data)
		return &bytesValue{value: data}, err
	} else if vr == vrraw.OtherWord {
		// OW -> stream of 16 bit words
		if vl%2 != 0 {
			return nil, fmt.Errorf("error reading bytes element (%v) value: %w", t, ErrorOWRequiresEvenVL)
		}
		if left := r.rawReader.BytesLeftUntilLimit(); int64(vl) > left {
			if left <= 0 {
				return nil, fmt.Errorf("error reading bytes element (%v) value: %w", t, io.EOF)
			}
			return nil, fmt.Errorf("error reading bytes element (%v) value: %w", t, io.ErrUnexpectedEOF)
		}

		data := make([]byte, vl)
		if _, err := io.ReadFull(r.rawReader, data); err != nil {
			return nil, fmt.Errorf("error reading bytes element (%v) value: %w", t, err)
		}
		if r.rawReader.ByteOrder() == binary.BigEndian {
			for d := data; len(d) >= 2; d = d[2:] {
				d[0], d[1] = d[1], d[0]
			}
		}
		return &bytesValue{value: data}, nil
	}

	return nil, fmt.Errorf("error reading bytes element (%v): %w", t, ErrorUnsupportedVR)
}

func (r *reader) readString(t tag.Tag, vr string, vl uint32) (Value, error) {
	if vl == tag.VLUndefinedLength {
		return nil, ErrorExpectedDefinedLength
	}

	str, err := r.rawReader.ReadString(vl)
	if err != nil {
		return nil, fmt.Errorf("error reading string element (%v) value: %w", t, err)
	}
	onlySpaces := true
	for _, char := range str {
		if !unicode.IsSpace(char) {
			onlySpaces = false
		}
	}
	if !onlySpaces {
		// String may have '\0' suffix if its length is odd.
		str = strings.Trim(str, " \000")
	}

	// Split multiple strings
	strs := strings.Split(str, "\\")
	return &stringsValue{value: strs}, nil
}

func (r *reader) readFloat(t tag.Tag, vr string, vl uint32) (Value, error) {
	err := r.rawReader.PushLimit(int64(vl))
	if err != nil {
		return nil, err
	}
	retVal := &floatsValue{value: make([]float64, 0, vl/2)}
	for !r.rawReader.IsLimitExhausted() {
		switch vr {
		case vrraw.FloatingPointSingle:
			val, err := r.rawReader.ReadFloat32()
			if err != nil {
				return nil, fmt.Errorf("error reading floating point element (%v) value: %w", t, err)
			}
			// TODO(suyashkumar): revisit this hack to prevent some internal representation issues upconverting from
			// float32 to float64. There is no loss of precision, but the value gets some additional significant digits
			// when using golang casting. This approach prevents those artifacts, but is less efficient.
			pval, err := strconv.ParseFloat(fmt.Sprint(val), 64)
			if err != nil {
				return nil, fmt.Errorf("error reading floating point element (%v) value during strconv.ParseFloat: %w", t, err)
			}
			retVal.value = append(retVal.value, pval)
			break
		case vrraw.FloatingPointDouble:
			val, err := r.rawReader.ReadFloat64()
			if err != nil {
				return nil, fmt.Errorf("error reading floating point element (%v) value: %w", t, err)
			}
			retVal.value = append(retVal.value, val)
			break
		default:
			return nil, fmt.Errorf("error reading floating point element(%v) value: unsupported VR: %w", t, errorUnableToParseFloat)
		}
	}
	r.rawReader.PopLimit()
	return retVal, nil
}

func (r *reader) readDate(t tag.Tag, vr string, vl uint32) (Value, error) {
	rawDate, err := r.rawReader.ReadString(vl)
	if err != nil {
		return nil, fmt.Errorf("error reading date element (%v) value: %w", t, err)
	}
	date := strings.Trim(rawDate, " \000")

	return &stringsValue{value: []string{date}}, nil

}

func (r *reader) readInt(t tag.Tag, vr string, vl uint32) (Value, error) {
	// TODO: add other integer types here
	err := r.rawReader.PushLimit(int64(vl))
	if err != nil {
		return nil, err
	}
	retVal := &intsValue{value: make([]int, 0, vl/2)}
	for !r.rawReader.IsLimitExhausted() {
		switch vr {
		case vrraw.UnsignedShort, vrraw.AttributeTag:
			val, err := r.rawReader.ReadUInt16()
			if err != nil {
				return nil, fmt.Errorf("error reading int element (%v) value (ReadUInt16): %w", t, err)
			}
			retVal.value = append(retVal.value, int(val))
			break
		case vrraw.UnsignedLong:
			val, err := r.rawReader.ReadUInt32()
			if err != nil {
				return nil, fmt.Errorf("error reading int element (%v) value (ReadUInt32): %w", t, err)
			}
			retVal.value = append(retVal.value, int(val))
			break
		case vrraw.SignedLong:
			val, err := r.rawReader.ReadInt32()
			if err != nil {
				return nil, fmt.Errorf("error reading int element (%v) value (ReadInt32): %w", t, err)
			}
			retVal.value = append(retVal.value, int(val))
			break
		case vrraw.SignedShort:
			val, err := r.rawReader.ReadInt16()
			if err != nil {
				return nil, fmt.Errorf("error reading int element (%v) value (ReadInt16): %w", t, err)
			}
			retVal.value = append(retVal.value, int(val))
			break
		default:
			return nil, fmt.Errorf("unable to parse integer type due to unknown VR %v", vr)
		}
	}
	r.rawReader.PopLimit()
	return retVal, err
}

// readElement reads the next element. If the next element is a sequence element,
// it may result in a collection of Elements. It takes a pointer to the Dataset of
// elements read so far, since previously read elements may be needed to parse
// certain Elements (like native PixelData). If the Dataset is nil, it is
// treated as an empty Dataset.
func (r *reader) readElement(d *Dataset, fc chan<- *frame.Frame) (*Element, error) {
	t, err := r.readTag()
	if err != nil {
		return nil, fmt.Errorf("readElement: error when reading element tag: %w", err)
	}
	debug.Logf("readElement: tag: %s", t.String())

	readImplicit := r.rawReader.IsImplicit()
	if *t == tag.Item {
		// Always read implicit for item elements
		readImplicit = true
	}

	vr, err := r.readVR(readImplicit, *t)
	if err != nil {
		return nil, fmt.Errorf("readElement: error when reading VR for element %v: %w", t, err)
	}
	debug.Logf("readElement: vr: %s", vr)

	vl, err := r.readVL(readImplicit, *t, vr)
	if err != nil {
		return nil, fmt.Errorf("readElement: error when reading VL for element %v: %w", t, err)
	}
	debug.Logf("readElement: vl: %d", vl)

	val, err := r.readValue(*t, vr, vl, readImplicit, d, fc)
	if err != nil {
		return nil, fmt.Errorf("readElement: error when reading value for element %v: %w", t, err)
	}

	return &Element{Tag: *t, ValueRepresentation: tag.GetVRKind(*t, vr), RawValueRepresentation: vr, ValueLength: vl, Value: val}, nil
}

// Read an Item object as raw bytes, useful when parsing encapsulated PixelData.
// This returns the read raw item, an indication if this is the end of the set
// of items, and a possible error.
func (r *reader) readRawItem(shouldSkip bool) ([]byte, bool, error) {
	t, err := r.readTag()
	if err != nil {
		return nil, true, fmt.Errorf("readRawItem: error when reading item tag: %w", err)
	}
	// Item is always encoded implicit. PS3.6 7.5
	vr, err := r.readVR(true, *t)
	if err != nil {
		return nil, true, fmt.Errorf("readRawItem: error when reading VR for item %v: %w", t, err)
	}
	vl, err := r.readVL(true, *t, vr)
	if err != nil {
		return nil, true, fmt.Errorf("readRawItem: error when reading VL for item %v: %w", t, err)
	}

	if *t == tag.SequenceDelimitationItem {
		if vl != 0 {
			log.Printf("SequenceDelimitationItem's VL != 0: %d", vl)
		}
		return nil, true, nil
	}
	if *t != tag.Item {
		log.Printf("Expect Item in pixeldata but found tag %s", tag.DebugString(*t))
		return nil, false, nil
	}
	if vl == tag.VLUndefinedLength {
		log.Println("Expect defined-length item in pixeldata")
		return nil, false, nil
	}
	if vr != "NA" {
		return nil, true, fmt.Errorf("readRawItem: expected VR=NA, got VR=%s", vr)
	}

	if shouldSkip {
		if err := r.rawReader.Skip(int64(vl)); err != nil {
			return nil, false, fmt.Errorf("readRawItem: error when skipping item %v (vl=%d): %w", t, vl, err)
		}
	} else {
		data := make([]byte, vl)
		_, err = io.ReadFull(r.rawReader, data)
		if err != nil {
			return nil, false, fmt.Errorf("readRawItem: error when reading item %v value: %w", t, err)
		}
		return data, false, nil
	}
	return nil, false, nil
}

// moreToRead returns true if there is more to read from the underlying dicom.
func (r *reader) moreToRead() bool {
	return !r.rawReader.IsLimitExhausted()
}
