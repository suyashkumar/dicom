package dicom

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"math/rand"
	"strconv"
	"testing"

	"github.com/google/go-cmp/cmp/cmpopts"

	"github.com/suyashkumar/dicom/pkg/vrraw"

	"github.com/suyashkumar/dicom/pkg/dicomio"
	"github.com/suyashkumar/dicom/pkg/frame"

	"github.com/google/go-cmp/cmp"

	"github.com/suyashkumar/dicom/pkg/tag"
)

func TestReadTag(t *testing.T) {
	cases := []struct {
		name    string
		data    []byte
		wantTag tag.Tag
		wantErr error
	}{
		{
			name:    "basic",
			data:    buildTagData(t, tag.Rows),
			wantTag: tag.Rows,
			wantErr: nil,
		},
		{
			name:    "custom",
			data:    buildTagData(t, tag.Tag{0x0011, 0x0010}),
			wantTag: tag.Tag{0x0011, 0x0010},
			wantErr: nil,
		},
		{
			name:    "expected EOF on group read",
			data:    []byte{0x1},
			wantErr: io.EOF,
		},
		{
			name:    "expected EOF on element read",
			data:    []byte{0x1, 0x2},
			wantErr: io.EOF,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			data := bytes.NewBuffer(tc.data)

			r := &reader{
				rawReader: dicomio.NewReader(bufio.NewReader(data), binary.LittleEndian, int64(data.Len())),
			}
			gotTag, err := r.readTag()
			if !errors.Is(err, tc.wantErr) {
				t.Errorf("TestReadTag: unexpected err. got: %v, want: %v", err, tc.wantErr)
			}

			if gotTag != nil && !gotTag.Equals(tc.wantTag) {
				t.Errorf("TestReadTag: unexpected output. got: %v, want: %v", gotTag, tc.wantTag)
			}
		})
	}

}

func TestReadFloat_float64(t *testing.T) {
	cases := []struct {
		name        string
		floats      []float64
		VR          string
		want        Value
		expectedErr error
	}{
		{
			name:        "float64",
			floats:      []float64{20.1, 32.22},
			VR:          vrraw.FloatingPointDouble,
			want:        &floatsValue{value: []float64{20.1, 32.22}},
			expectedErr: nil,
		},
		{
			name:        "float64 with wrong VR",
			floats:      []float64{20.1, 32.22},
			VR:          "XX",
			want:        nil,
			expectedErr: errorUnableToParseFloat,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			data := bytes.Buffer{}
			for _, fl := range tc.floats {
				if err := binary.Write(&data, binary.LittleEndian, fl); err != nil {
					t.Errorf("TestReadFloat: Unable to setup test buffer")
				}
			}

			r := &reader{
				rawReader: dicomio.NewReader(bufio.NewReader(&data), binary.LittleEndian, int64(data.Len())),
			}
			got, err := r.readFloat(tag.Tag{}, tc.VR, uint32(data.Len()))
			if !errors.Is(err, tc.expectedErr) {
				t.Fatalf("readFloat(r, tg, %s, %d) got unexpected error: got: %v, want: %v", tc.VR, data.Len(), err, tc.expectedErr)
			}
			if diff := cmp.Diff(got, tc.want, cmp.AllowUnexported(floatsValue{})); diff != "" {
				t.Errorf("readFloat(r, tg, %s, %d) unexpected diff: %s", tc.VR, data.Len(), diff)
			}
		})
	}
}

func TestReadFloat_float32(t *testing.T) {
	cases := []struct {
		name        string
		floats      []float32
		VR          string
		want        Value
		expectedErr error
	}{
		{
			name:        "float32",
			floats:      []float32{20.1001, 32.22},
			VR:          vrraw.FloatingPointSingle,
			want:        &floatsValue{value: []float64{20.1001, 32.22}},
			expectedErr: nil,
		},
		{
			name:        "float32 with wrong VR",
			floats:      []float32{20.1001, 32.22},
			VR:          "XX",
			want:        nil,
			expectedErr: errorUnableToParseFloat,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			data := bytes.Buffer{}
			for _, fl := range tc.floats {
				if err := binary.Write(&data, binary.LittleEndian, fl); err != nil {
					t.Errorf("TestReadFloat: Unable to setup test buffer")
				}
			}

			r := &reader{
				rawReader: dicomio.NewReader(bufio.NewReader(&data), binary.LittleEndian, int64(data.Len())),
			}
			got, err := r.readFloat(tag.Tag{}, tc.VR, uint32(data.Len()))
			if !errors.Is(err, tc.expectedErr) {
				t.Fatalf("readFloat(r, tg, %s, %d) got unexpected error: got: %v, want: %v", tc.VR, data.Len(), err, tc.expectedErr)
			}
			if diff := cmp.Diff(got, tc.want, cmp.AllowUnexported(floatsValue{})); diff != "" {
				t.Errorf("readFloat(r, tg, %s, %d) unexpected diff: %s", tc.VR, data.Len(), diff)
			}
		})
	}
}

func TestReadOWBytes(t *testing.T) {
	cases := []struct {
		name        string
		bytes       []byte
		VR          string
		want        Value
		expectedErr error
	}{
		{
			name:        "OW VR with even-number bytes",
			bytes:       []byte{0x1, 0x2, 0x3, 0x4},
			VR:          vrraw.OtherWord,
			want:        &bytesValue{value: []byte{0x1, 0x2, 0x3, 0x4}},
			expectedErr: nil,
		},
		{
			name:        "UN VR even-number bytes",
			bytes:       []byte{0x1, 0x2, 0x3, 0x4},
			VR:          vrraw.Unknown,
			want:        &bytesValue{value: []byte{0x1, 0x2, 0x3, 0x4}},
			expectedErr: nil,
		},
		{
			name:        "error on odd-number bytes",
			bytes:       []byte{0x1, 0x2, 0x3},
			VR:          vrraw.OtherWord,
			want:        nil,
			expectedErr: ErrorOWRequiresEvenVL,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			data := bytes.Buffer{}
			if err := binary.Write(&data, binary.LittleEndian, tc.bytes); err != nil {
				t.Errorf("TestReadOWBytes: Unable to setup test buffer")
			}

			r := &reader{rawReader: dicomio.NewReader(bufio.NewReader(&data), binary.LittleEndian, int64(data.Len()))}

			got, err := r.readBytes(tag.Tag{}, tc.VR, uint32(data.Len()))
			if !errors.Is(err, tc.expectedErr) {
				t.Fatalf("readBytes(r, tg, %s, %d) got unexpected error: got: %v, want: %v", tc.VR, data.Len(), err, tc.expectedErr)
			}
			if diff := cmp.Diff(got, tc.want, cmp.AllowUnexported(bytesValue{})); diff != "" {
				t.Errorf("readBytes(r, tg, %s, %d) unexpected diff: %s", tc.VR, data.Len(), diff)
			}
		})
	}
}

func TestReadUndefinedLengthByteValue(t *testing.T) {
	cases := []struct {
		name        string
		bytes       []byte
		want        Value
		expectedErr error
	}{
		{
			name: "happy path",
			bytes: []byte{
				0xfe, 0xff, 0x00, 0xe0, // item tag (fffe, e000)
				0x04, 0x00, 0x00, 0x00, // length 4
				0x01, 0x02, 0x03, 0x04, // data (4 bytes)
				0xfe, 0xff, 0xdd, 0xe0, // sequence delimitation item tag (fffe, e0dd)
				0x00, 0x00, 0x00, 0x00, // length 0 (required)
			},
			want:        &bytesValue{value: []byte{0x01, 0x02, 0x03, 0x04}},
			expectedErr: nil,
		},
		{
			name: "not formatted as sequence",
			bytes: []byte{
				0x01, 0x02, 0x03, 0x04, // data (4 bytes)
			},
			want:        &bytesValue{value: []byte{}},
			expectedErr: io.EOF,
		},
		{
			name: "missing delimitation item",
			bytes: []byte{
				0xfe, 0xff, 0x00, 0xe0, // item tag (fffe, e000)
				0x04, 0x00, 0x00, 0x00, // length 4
				0x01, 0x02, 0x03, 0x04, // data (4 bytes)
			},
			want:        &bytesValue{value: []byte{}},
			expectedErr: ErrorExpectedSequenceDelimitation,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			data := bytes.Buffer{}
			if err := binary.Write(&data, binary.LittleEndian, tc.bytes); err != nil {
				t.Errorf("TestReadOWBytes: Unable to setup test buffer")
			}

			r := &reader{rawReader: dicomio.NewReader(bufio.NewReader(&data), binary.LittleEndian, int64(data.Len()))}

			got, err := r.readUndefinedLengthByteValue()
			if tc.expectedErr != nil {
				if !errors.Is(err, tc.expectedErr) {
					t.Fatalf("readUndefinedLengthByteValue got unexpected error: got: %v, want: %v", err, tc.expectedErr)
				}
			} else if diff := cmp.Diff(got, tc.want, cmp.AllowUnexported(bytesValue{})); diff != "" {
				t.Errorf("readUndefinedLengthByteValue unexpected diff: %s", diff)
			}
		})
	}
}

func TestReadNativeFrames(t *testing.T) {
	cases := []struct {
		Name              string
		existingData      Dataset
		uint16Data        []uint16
		dataBytes         []byte
		uint32Data        []uint32
		expectedPixelData *PixelDataInfo
		expectedError     error
		pixelVLOverride   uint32
		parseOptSet       parseOptSet
	}{
		{
			Name: "5x5, 1 frame, 1 samples/pixel, bitsAllocated=16",
			existingData: Dataset{Elements: []*Element{
				mustNewElement(tag.Rows, []int{5}),
				mustNewElement(tag.Columns, []int{5}),
				mustNewElement(tag.NumberOfFrames, []string{"1"}),
				mustNewElement(tag.BitsAllocated, []int{16}),
				mustNewElement(tag.SamplesPerPixel, []int{1}),
			}},
			uint16Data: []uint16{1, 2, 3, 4, 5, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0},
			expectedPixelData: &PixelDataInfo{
				IsEncapsulated: false,
				Frames: []*frame.Frame{
					{
						Encapsulated: false,
						NativeData: &frame.NativeFrame[uint16]{
							InternalBitsPerSample:   16,
							InternalRows:            5,
							InternalCols:            5,
							InternalSamplesPerPixel: 1,
							RawData:                 []uint16{1, 2, 3, 4, 5, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0},
						},
					},
				},
			},
			expectedError: nil,
		},
		{
			Name: "2x2, 3 frames, 1 samples/pixel, bitsAllocated=16",
			existingData: Dataset{Elements: []*Element{
				mustNewElement(tag.Rows, []int{2}),
				mustNewElement(tag.Columns, []int{2}),
				mustNewElement(tag.NumberOfFrames, []string{"3"}),
				mustNewElement(tag.BitsAllocated, []int{16}),
				mustNewElement(tag.SamplesPerPixel, []int{1}),
			}},
			uint16Data: []uint16{1, 2, 3, 2, 1, 2, 3, 2, 1, 2, 3, 0},
			expectedPixelData: &PixelDataInfo{
				IsEncapsulated: false,
				Frames: []*frame.Frame{
					{
						Encapsulated: false,
						NativeData: &frame.NativeFrame[uint16]{
							InternalBitsPerSample:   16,
							InternalRows:            2,
							InternalCols:            2,
							InternalSamplesPerPixel: 1,
							RawData:                 []uint16{1, 2, 3, 2},
						},
					},
					{
						Encapsulated: false,
						NativeData: &frame.NativeFrame[uint16]{
							InternalBitsPerSample:   16,
							InternalRows:            2,
							InternalCols:            2,
							InternalSamplesPerPixel: 1,
							RawData:                 []uint16{1, 2, 3, 2},
						},
					},
					{
						Encapsulated: false,
						NativeData: &frame.NativeFrame[uint16]{
							InternalBitsPerSample:   16,
							InternalRows:            2,
							InternalCols:            2,
							InternalSamplesPerPixel: 1,
							RawData:                 []uint16{1, 2, 3, 0},
						},
					},
				},
			},
			expectedError: nil,
		},
		{
			Name: "2x2, 2 frames, 2 samples/pixel, bitsAllocated=16",
			existingData: Dataset{Elements: []*Element{
				mustNewElement(tag.Rows, []int{2}),
				mustNewElement(tag.Columns, []int{2}),
				mustNewElement(tag.NumberOfFrames, []string{"2"}),
				mustNewElement(tag.BitsAllocated, []int{16}),
				mustNewElement(tag.SamplesPerPixel, []int{2}),
			}},
			uint16Data: []uint16{1, 2, 3, 2, 1, 2, 3, 2, 1, 2, 3, 2, 1, 2, 3, 5},
			expectedPixelData: &PixelDataInfo{
				IsEncapsulated: false,
				Frames: []*frame.Frame{
					{
						Encapsulated: false,
						NativeData: &frame.NativeFrame[uint16]{
							InternalBitsPerSample:   16,
							InternalRows:            2,
							InternalCols:            2,
							InternalSamplesPerPixel: 2,
							RawData:                 []uint16{1, 2, 3, 2, 1, 2, 3, 2},
						},
					},
					{
						Encapsulated: false,
						NativeData: &frame.NativeFrame[uint16]{
							InternalBitsPerSample:   16,
							InternalRows:            2,
							InternalCols:            2,
							InternalSamplesPerPixel: 2,
							RawData:                 []uint16{1, 2, 3, 2, 1, 2, 3, 5},
						},
					},
				},
			},
			expectedError: nil,
		},
		{
			Name: "bitsAllocated=32",
			existingData: Dataset{Elements: []*Element{
				mustNewElement(tag.Rows, []int{5}),
				mustNewElement(tag.Columns, []int{5}),
				mustNewElement(tag.NumberOfFrames, []string{"1"}),
				mustNewElement(tag.BitsAllocated, []int{32}),
				mustNewElement(tag.SamplesPerPixel, []int{1}),
			}},
			uint32Data: []uint32{1, 2, 3, 4, 5, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0},
			expectedPixelData: &PixelDataInfo{
				IsEncapsulated: false,
				Frames: []*frame.Frame{
					{
						Encapsulated: false,
						NativeData: &frame.NativeFrame[uint32]{
							InternalBitsPerSample:   32,
							InternalRows:            5,
							InternalCols:            5,
							InternalSamplesPerPixel: 1,
							RawData:                 []uint32{1, 2, 3, 4, 5, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0},
						},
					},
				},
			},
			expectedError: nil,
		},
		{
			Name: "insufficient bytes, uint32",
			existingData: Dataset{Elements: []*Element{
				mustNewElement(tag.Rows, []int{2}),
				mustNewElement(tag.Columns, []int{2}),
				mustNewElement(tag.NumberOfFrames, []string{"2"}),
				mustNewElement(tag.BitsAllocated, []int{32}),
				mustNewElement(tag.SamplesPerPixel, []int{2}),
			}},
			uint16Data:        []uint16{1, 2, 3, 2, 1, 2, 3, 2, 1, 2, 3, 2, 1, 2, 3},
			expectedPixelData: nil,
			expectedError:     ErrorMismatchPixelDataLength,
		},
		{
			Name: "redundant bytes, uint32",
			existingData: Dataset{Elements: []*Element{
				mustNewElement(tag.Rows, []int{2}),
				mustNewElement(tag.Columns, []int{2}),
				mustNewElement(tag.NumberOfFrames, []string{"1"}),
				mustNewElement(tag.BitsAllocated, []int{32}),
				mustNewElement(tag.SamplesPerPixel, []int{2}),
			}},
			uint16Data:        []uint16{1, 2, 3, 2, 1, 2, 3, 2, 1, 2, 3, 2, 1, 2, 3, 2, 2},
			expectedPixelData: nil,
			expectedError:     ErrorMismatchPixelDataLength,
		},
		{
			Name: "redundant bytes, uint32 with allowing mismatch length",
			existingData: Dataset{Elements: []*Element{
				mustNewElement(tag.Rows, []int{2}),
				mustNewElement(tag.Columns, []int{2}),
				mustNewElement(tag.NumberOfFrames, []string{"1"}),
				mustNewElement(tag.BitsAllocated, []int{32}),
				mustNewElement(tag.SamplesPerPixel, []int{2}),
			}},
			uint16Data: []uint16{1, 2, 3, 2, 1, 2, 3, 2, 1, 2, 3, 2, 1, 2, 3, 2, 2},
			expectedPixelData: &PixelDataInfo{
				ParseErr: ErrorMismatchPixelDataLength,
				Frames: []*frame.Frame{
					{
						EncapsulatedData: frame.EncapsulatedFrame{
							Data: []byte{1, 0, 2, 0, 3, 0, 2, 0, 1, 0, 2, 0, 3, 0, 2, 0, 1, 0, 2, 0, 3, 0, 2, 0, 1, 0, 2, 0, 3, 0, 2, 0, 2, 0},
						},
					},
				},
			},
			parseOptSet:   parseOptSet{allowMismatchPixelDataLength: true},
			expectedError: nil,
		},
		{
			Name: "missing Columns",
			existingData: Dataset{Elements: []*Element{
				mustNewElement(tag.Rows, []int{5}),
				mustNewElement(tag.NumberOfFrames, []string{"1"}),
				mustNewElement(tag.BitsAllocated, []int{16}),
				mustNewElement(tag.SamplesPerPixel, []int{1}),
			}},
			uint16Data:        []uint16{1, 2, 3, 4, 5, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0},
			expectedPixelData: nil,
			expectedError:     ErrorElementNotFound,
		},
		{
			Name: "unsupported BitsAllocated",
			existingData: Dataset{Elements: []*Element{
				mustNewElement(tag.Rows, []int{5}),
				mustNewElement(tag.Columns, []int{2}),
				mustNewElement(tag.NumberOfFrames, []string{"1"}),
				mustNewElement(tag.BitsAllocated, []int{24}),
				mustNewElement(tag.SamplesPerPixel, []int{1}),
			}},
			uint16Data:        []uint16{1, 2, 3, 4, 5, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0},
			expectedPixelData: nil,
			expectedError:     ErrorUnsupportedBitsAllocated,
		},
		{
			Name: "3x3, 3 frames, 1 samples/pixel, bytes data (uint8) with padded 0",
			existingData: Dataset{Elements: []*Element{
				mustNewElement(tag.Rows, []int{3}),
				mustNewElement(tag.Columns, []int{3}),
				mustNewElement(tag.NumberOfFrames, []string{"3"}),
				mustNewElement(tag.BitsAllocated, []int{8}),
				mustNewElement(tag.SamplesPerPixel, []int{1}),
			}},
			dataBytes: []byte{11, 12, 13, 21, 22, 23, 31, 32, 33, 11, 12, 13, 21, 22, 23, 31, 32, 33, 11, 12, 13, 21, 22, 23, 31, 32, 33, 0}, // there is a 28th byte to make total value length even, as required by DICOM spec
			expectedPixelData: &PixelDataInfo{
				IsEncapsulated: false,
				Frames: []*frame.Frame{
					{
						Encapsulated: false,
						NativeData: &frame.NativeFrame[uint8]{
							InternalBitsPerSample:   8,
							InternalRows:            3,
							InternalCols:            3,
							InternalSamplesPerPixel: 1,
							RawData:                 []uint8{11, 12, 13, 21, 22, 23, 31, 32, 33},
						},
					},

					{
						Encapsulated: false,
						NativeData: &frame.NativeFrame[uint8]{
							InternalBitsPerSample:   8,
							InternalRows:            3,
							InternalCols:            3,
							InternalSamplesPerPixel: 1,
							RawData:                 []uint8{11, 12, 13, 21, 22, 23, 31, 32, 33},
						},
					},
					{
						Encapsulated: false,
						NativeData: &frame.NativeFrame[uint8]{
							InternalBitsPerSample:   8,
							InternalRows:            3,
							InternalCols:            3,
							InternalSamplesPerPixel: 1,
							RawData:                 []uint8{11, 12, 13, 21, 22, 23, 31, 32, 33},
						},
					},
				},
			},
			expectedError: nil,
		},
		{
			Name: "1x1, 3 frames, 3 samples/pixel, bytes data (uint8) with padded 0",
			existingData: Dataset{Elements: []*Element{
				mustNewElement(tag.Rows, []int{1}),
				mustNewElement(tag.Columns, []int{1}),
				mustNewElement(tag.NumberOfFrames, []string{"3"}),
				mustNewElement(tag.BitsAllocated, []int{8}),
				mustNewElement(tag.SamplesPerPixel, []int{3}),
			}},
			dataBytes: []byte{1, 2, 3, 1, 2, 3, 1, 2, 3, 0}, // 10th byte to make total value length even
			expectedPixelData: &PixelDataInfo{
				IsEncapsulated: false,
				Frames: []*frame.Frame{
					{
						Encapsulated: false,
						NativeData: &frame.NativeFrame[uint8]{
							InternalBitsPerSample:   8,
							InternalRows:            1,
							InternalCols:            1,
							InternalSamplesPerPixel: 3,
							RawData:                 []uint8{1, 2, 3},
						},
					},
					{
						Encapsulated: false,
						NativeData: &frame.NativeFrame[uint8]{
							InternalBitsPerSample:   8,
							InternalRows:            1,
							InternalCols:            1,
							InternalSamplesPerPixel: 3,
							RawData:                 []uint8{1, 2, 3},
						},
					},
					{
						Encapsulated: false,
						NativeData: &frame.NativeFrame[uint8]{
							InternalBitsPerSample:   8,
							InternalRows:            1,
							InternalCols:            1,
							InternalSamplesPerPixel: 3,
							RawData:                 []uint8{1, 2, 3},
						},
					},
				},
			},
			expectedError: nil,
		},
		{
			Name: "1x1, 2 frames, 3 samples/pixel, bad pixel length",
			existingData: Dataset{Elements: []*Element{
				mustNewElement(tag.Rows, []int{1}),
				mustNewElement(tag.Columns, []int{1}),
				mustNewElement(tag.NumberOfFrames, []string{"2"}),
				mustNewElement(tag.BitsAllocated, []int{8}),
				mustNewElement(tag.SamplesPerPixel, []int{3}),
			}},
			dataBytes:         []byte{1, 2, 3, 1, 2, 3},
			expectedPixelData: nil,
			pixelVLOverride:   7,
			expectedError:     ErrorExpectedEvenLength,
		},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.Name, func(t *testing.T) {
			dcmdata := bytes.Buffer{}
			var expectedBytes int

			if len(tc.dataBytes) != 0 {
				// writing byte-by-byte
				expectedBytes = len(tc.dataBytes)
				for _, item := range tc.dataBytes {
					if err := binary.Write(&dcmdata, binary.LittleEndian, item); err != nil {
						t.Errorf("TestReadNativeFrames: Unable to setup test buffer")
					}
				}
			} else if len(tc.uint16Data) != 0 {
				// writing 2 bytes (uint16) at a time
				expectedBytes = len(tc.uint16Data) * 2
				for _, item := range tc.uint16Data {
					if err := binary.Write(&dcmdata, binary.LittleEndian, item); err != nil {
						t.Errorf("TestReadNativeFrames: Unable to setup test buffer")
					}
				}
			} else if len(tc.uint32Data) != 0 {
				expectedBytes = len(tc.uint32Data) * 4
				for _, item := range tc.uint32Data {
					if err := binary.Write(&dcmdata, binary.LittleEndian, item); err != nil {
						t.Errorf("TestReadNativeFrames: Unable to setup test buffer")
					}
				}
			}

			var vl uint32
			if tc.pixelVLOverride > 0 {
				vl = tc.pixelVLOverride
			} else {
				vl = uint32(dcmdata.Len())
			}

			r := &reader{
				rawReader: dicomio.NewReader(bufio.NewReader(&dcmdata), binary.LittleEndian, int64(dcmdata.Len())),
				opts:      tc.parseOptSet,
			}

			pixelData, bytesRead, err := r.readNativeFrames(&tc.existingData, nil, vl)
			if !errors.Is(err, tc.expectedError) {
				t.Errorf("TestReadNativeFrames(%+v): did not get expected error. got: %v, want: %v", tc, err, tc.expectedError)
			}
			if err == nil && bytesRead != expectedBytes {
				t.Errorf("TestReadNativeFrames(%+v): did not read expected number of bytes. got: %d, want: %d", tc, bytesRead, expectedBytes)
			}

			if diff := cmp.Diff(tc.expectedPixelData, pixelData, cmpopts.EquateErrors()); diff != "" {
				t.Errorf("TestReadNativeFrames(%+v): unexpected diff: %v", tc, diff)
			}
		})
	}
}

func TestReadPixelData_SkipPixelData(t *testing.T) {
	cases := []struct {
		name string
		vl   uint32
		data []byte
	}{
		{
			name: "NativePixelData",
			vl:   6,
			data: []byte{1, 2, 3, 4, 5, 6},
		},
		{
			name: "EncapsulatedPixelData",
			vl:   tag.VLUndefinedLength,
			data: makeEncapsulatedSequence(t),
		},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			opts := parseOptSet{skipPixelData: true}
			dcmdata := bytes.NewBuffer(tc.data)

			r := &reader{
				rawReader: dicomio.NewReader(bufio.NewReader(dcmdata), binary.LittleEndian, int64(dcmdata.Len())),
				opts:      opts,
			}
			val, err := r.readPixelData(tc.vl, &Dataset{}, nil)
			if err != nil {
				t.Errorf("unexpected error in readPixelData: %v", err)
			}
			pixelVal, ok := val.GetValue().(PixelDataInfo)
			if !ok {
				t.Errorf("Expected value to be of type PixelDataInfo")
			}
			if !pixelVal.IntentionallySkipped {
				t.Errorf("Expected PixelDataInfo to have IntentionallySkipped=true")
			}
		})
	}
}

// Used to encode the data from the generated headers.
type headerData struct {
	// The byte encoded header data.
	HeaderBytes *bytes.Buffer
	// The decoded elements conforming the header.
	Elements []*Element
}

// Write a collection of elements and return them as an encoded buffer of bytes.
func writeElements(elements []*Element) ([]byte, error) {
	buff := bytes.Buffer{}
	dcmWriter, err := NewWriter(&buff)
	if err != nil {
		return []byte{}, err
	}
	dcmWriter.SetTransferSyntax(binary.LittleEndian, true)

	for _, e := range elements {
		err := dcmWriter.WriteElement(e)
		if err != nil {
			return nil, err
		}
	}
	data := buff.Bytes()
	return data, nil
}

// Returns a fake DICOM group 2 header with the FileMetaInformationGroupLength tag missing (0x0002,0x0000).
func headerWithNoFileMetaInformationGroupLength() (*headerData, error) {
	headerData := new(headerData)

	elements := []*Element{
		mustNewElement(tag.MediaStorageSOPClassUID, []string{"SecondaryCapture"}),
		mustNewElement(tag.MediaStorageSOPInstanceUID, []string{"1.3.6.1.4.1.35190.4.1.20210608.607733549593"}),
		mustNewElement(tag.TransferSyntaxUID, []string{"=RLELossless"}),
		mustNewElement(tag.ImplementationClassUID, []string{"1.6.6.1.4.1.9590.100.1.0.100.4.0"}),
		mustNewElement(tag.SOPInstanceUID, []string{"1.3.6.1.4.1.35190.4.1.20210608.607733549593"}),
	}
	data, err := writeElements(elements)
	if err != nil {
		return nil, err
	}

	// Construct valid DICOM header preamble.
	magicWord := []byte("DICM")
	preamble := make([]byte, 128)
	preamble = append(preamble, magicWord...)
	headerBytes := append(preamble, data...)
	headerData.HeaderBytes = bytes.NewBuffer(headerBytes)
	headerData.Elements = elements[0 : len(elements)-1]
	return headerData, nil
}

// Returns a fake DICOM group 2 header with a FileMetaInformationGroupLength tag (0x0002,0x0000).
func headerWithFileMetaInformationGroupLength() (*headerData, error) {
	headerData := new(headerData)

	sopInstanceUidElement := mustNewElement(tag.SOPInstanceUID, []string{"1.3.6.1.4.1.35190.4.1.20210608.607733549593"})
	elements := []*Element{
		mustNewElement(tag.FileMetaInformationVersion, []byte{0x00, 0x01}),
		mustNewElement(tag.MediaStorageSOPClassUID, []string{"1.2.276.0.7230010.3.1.0.1"}),
		mustNewElement(tag.MediaStorageSOPInstanceUID, []string{"1.3.6.1.4.1.35190.4.1.20210608.607733549593"}),
		mustNewElement(tag.TransferSyntaxUID, []string{"=RLELossless"}),
		mustNewElement(tag.ImplementationClassUID, []string{"1.2.276.0.7230010.3.0.3.6.7"}),
		mustNewElement(tag.ImplementationVersionName, []string{"OFFIS_DCMTK_367"}),
	}
	dataHeader, err := writeElements(elements)
	if err != nil {
		return nil, err
	}
	fileMetaInfoElement := mustNewElement(tag.FileMetaInformationGroupLength, []int{len(dataHeader)})
	dataFileMetaInfo, err := writeElements([]*Element{fileMetaInfoElement})
	if err != nil {
		return nil, err
	}
	dataSopInstanceUid, err := writeElements([]*Element{sopInstanceUidElement})
	if err != nil {
		return nil, err
	}
	data := append(dataFileMetaInfo, dataHeader...)
	data = append(data, dataSopInstanceUid...)

	// Construct valid DICOM header preamble.
	magicWord := []byte("DICM")
	preamble := make([]byte, 128)
	preamble = append(preamble, magicWord...)
	headerBytes := append(preamble, data...)
	headerData.HeaderBytes = bytes.NewBuffer(headerBytes)
	headerData.Elements = append([]*Element{fileMetaInfoElement}, elements...)
	return headerData, nil
}

func TestReadHeader_TryAllowErrorMetaElementGroupLength(t *testing.T) {
	opts := parseOptSet{allowMissingMetaElementGroupLength: true}

	t.Run("NoFileMetaInformationGroupLength", func(t *testing.T) {
		dcmheaderNoInfoGrpLen, err := headerWithNoFileMetaInformationGroupLength()
		if err != nil {
			t.Fatalf("unsuccessful generation of fake header data")
		} else {
			r := &reader{
				rawReader: dicomio.NewReader(bufio.NewReader(dcmheaderNoInfoGrpLen.HeaderBytes), binary.LittleEndian, int64(dcmheaderNoInfoGrpLen.HeaderBytes.Len())),
				opts:      opts,
			}
			r.rawReader.SetTransferSyntax(binary.LittleEndian, true)
			wantElements, err := r.readHeader()
			if err != nil {
				t.Errorf("unsuccessful readHeader when parse option %v is turned on and header has no MetaElementGroupLength tag", opts.allowMissingMetaElementGroupLength)
			}
			// Ensure dataset read from readHeader and the test header are the same except for the ValueLength field.
			if diff := cmp.Diff(wantElements, dcmheaderNoInfoGrpLen.Elements, cmp.AllowUnexported(allValues...), cmpopts.IgnoreFields(Element{}, "ValueLength")); diff != "" {
				t.Errorf("Elements parsed from test header do not match: %v", diff)
			}
		}
	})

	t.Run("WithFileMetaInformationGroupLength", func(t *testing.T) {
		dcmHeaderInfoGrpLen, err := headerWithFileMetaInformationGroupLength()
		if err != nil {
			t.Fatalf("unsuccessful generation of fake header data with FileMetaInformationGroupLength")
		} else {
			r := &reader{
				rawReader: dicomio.NewReader(bufio.NewReader(dcmHeaderInfoGrpLen.HeaderBytes), binary.LittleEndian, int64(dcmHeaderInfoGrpLen.HeaderBytes.Len())),
				opts:      opts,
			}
			r.rawReader.SetTransferSyntax(binary.LittleEndian, true)
			wantElements, err := r.readHeader()
			if err != nil {
				t.Errorf("unsuccessful readHeader when parse option %v is turned on and header has no MetaElementGroupLength tag", opts.allowMissingMetaElementGroupLength)
			}
			// Ensure dataset read from readHeader and the test header are the same except for the ValueLength field.
			if diff := cmp.Diff(wantElements, dcmHeaderInfoGrpLen.Elements, cmp.AllowUnexported(allValues...), cmpopts.IgnoreFields(Element{}, "ValueLength")); diff != "" {
				t.Errorf("Elements parsed from test header do not match: %v", diff)
			}
		}
	})
}

func TestReadPixelData_TrySkipProcessingPixelDataValue(t *testing.T) {
	opts := parseOptSet{skipProcessingPixelDataValue: true}
	valueBytes := []byte{1, 2, 3, 4, 5, 6}
	dcmdata := bytes.NewBuffer(valueBytes)

	r := &reader{
		rawReader: dicomio.NewReader(bufio.NewReader(dcmdata), binary.LittleEndian, int64(dcmdata.Len())),
		opts:      opts,
	}
	val, err := r.readPixelData(6, &Dataset{}, nil)
	if err != nil {
		t.Errorf("unexpected error in readPixelData: %v", err)
	}
	pixelVal, ok := val.GetValue().(PixelDataInfo)
	if !ok {
		t.Errorf("Expected value to be of type PixelDataInfo")
	}
	if !pixelVal.IntentionallyUnprocessed {
		t.Errorf("Expected PixelDataInfo to have IntentionallyUnprocessed=true")
	}
	if !cmp.Equal(pixelVal.UnprocessedValueData, valueBytes) {
		t.Errorf("expected UnprocessedValueData to match valueBytes. got: %v, want: %v", pixelVal.UnprocessedValueData, valueBytes)
	}

}

func makeEncapsulatedSequence(t *testing.T) []byte {
	t.Helper()
	buf := &bytes.Buffer{}
	w := dicomio.NewWriter(buf, binary.LittleEndian, true)

	writePixelData(w, tag.PixelData, &pixelDataValue{PixelDataInfo{IsEncapsulated: true, Frames: []*frame.Frame{
		{
			Encapsulated: true,
			EncapsulatedData: frame.EncapsulatedFrame{
				Data: []byte{1, 2, 3, 4},
			},
		},
	}}}, "", tag.VLUndefinedLength)

	return buf.Bytes()

}

func TestReadNativeFrames_OneBitAllocated(t *testing.T) {
	cases := []struct {
		Name              string
		existingData      Dataset
		data              []byte
		expectedPixelData *PixelDataInfo
		expectedError     error
		byteOrder         binary.ByteOrder
	}{
		{
			Name: "LittleEndian, 4x4, 1 frames, 1 samples/pixel",
			existingData: Dataset{Elements: []*Element{
				mustNewElement(tag.Rows, []int{4}),
				mustNewElement(tag.Columns, []int{4}),
				mustNewElement(tag.NumberOfFrames, []string{"1"}),
				mustNewElement(tag.BitsAllocated, []int{1}),
				mustNewElement(tag.SamplesPerPixel, []int{1}),
			}},
			data: []byte{0b00010111, 0b10010111},
			expectedPixelData: &PixelDataInfo{
				IsEncapsulated: false,
				Frames: []*frame.Frame{
					{
						Encapsulated: false,
						NativeData: &frame.NativeFrame[int]{
							InternalBitsPerSample:   1,
							InternalRows:            4,
							InternalCols:            4,
							InternalSamplesPerPixel: 1,
							RawData:                 []int{0, 0, 0, 1, 0, 1, 1, 1, 1, 0, 0, 1, 0, 1, 1, 1},
						},
					},
				},
			},
			expectedError: nil,
			byteOrder:     binary.LittleEndian,
		},
		{
			Name: "\"BigEndian\" (maybe), 4x4, 1 frames, 1 samples/pixel",
			existingData: Dataset{Elements: []*Element{
				mustNewElement(tag.Rows, []int{4}),
				mustNewElement(tag.Columns, []int{4}),
				mustNewElement(tag.NumberOfFrames, []string{"1"}),
				mustNewElement(tag.BitsAllocated, []int{1}),
				mustNewElement(tag.SamplesPerPixel, []int{1}),
			}},
			data: []byte{0b00010111, 0b10010111},
			expectedPixelData: &PixelDataInfo{
				IsEncapsulated: false,
				Frames: []*frame.Frame{
					{
						Encapsulated: false,
						NativeData: &frame.NativeFrame[int]{
							InternalBitsPerSample:   1,
							InternalRows:            4,
							InternalCols:            4,
							InternalSamplesPerPixel: 1,
							RawData:                 []int{0, 0, 0, 1, 0, 1, 1, 1, 1, 0, 0, 1, 0, 1, 1, 1},
						},
					},
				},
			},
			expectedError: nil,
			// For some reason, this doesn't make a difference, even though we
			// don't change the order in which we read the bits in the
			// implementation. For some reason, binary.Write isn't changing the
			// order of the bits (or it is, and we somehow always read it back
			// in the correct order).
			byteOrder: binary.BigEndian,
		},
	}
	for _, tc := range cases {
		t.Run(tc.Name, func(t *testing.T) {
			dcmdata := bytes.Buffer{}
			for _, item := range tc.data {
				if err := binary.Write(&dcmdata, tc.byteOrder, item); err != nil {
					t.Errorf("TestReadNativeFrames: Unable to setup test buffer")
				}
			}

			r := &reader{rawReader: dicomio.NewReader(bufio.NewReader(&dcmdata), tc.byteOrder, int64(dcmdata.Len()))}

			pixelData, _, err := r.readNativeFrames(&tc.existingData, nil, uint32(dcmdata.Len()))
			if !errors.Is(err, tc.expectedError) {
				t.Errorf("TestReadNativeFrames(%v): did not get expected error. got: %v, want: %v", tc.data, err, tc.expectedError)
			}

			if diff := cmp.Diff(tc.expectedPixelData, pixelData); diff != "" {
				t.Errorf("TestReadNativeFrames(%v): unexpected diff: %v\ndata:%v", tc.data, diff, pixelData)
			}
		})
	}
}

func BenchmarkReadNativeFrames(b *testing.B) {
	cases := []struct {
		Name            string
		Rows            int
		Cols            int
		NumFrames       int
		SamplesPerPixel int
	}{
		{
			Name:            "10x10, 10 frames, 1 sample/pixel",
			Rows:            10,
			Cols:            10,
			NumFrames:       10,
			SamplesPerPixel: 1,
		},
		{
			Name:            "100x100, 10 frames, 1 sample/pixel",
			Rows:            100,
			Cols:            100,
			NumFrames:       10,
			SamplesPerPixel: 1,
		},
		{
			Name:            "512x512, 10 frames, 1 sample/pixel",
			Rows:            512,
			Cols:            512,
			NumFrames:       10,
			SamplesPerPixel: 1,
		},
		{
			Name:            "512x512, 10 frames, 5 sample/pixel",
			Rows:            512,
			Cols:            512,
			NumFrames:       10,
			SamplesPerPixel: 5,
		},
	}
	for _, c := range cases {
		b.Run(c.Name, func(b *testing.B) {
			dataset, dataBytes := buildReadNativeFramesInput(c.Rows, c.Cols, c.NumFrames, c.SamplesPerPixel, b)
			bytesReader := bytes.NewReader(dataBytes)
			bufioReader := bufio.NewReader(bytesReader)
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				bytesReader.Reset(dataBytes)
				bufioReader.Reset(bytesReader)
				rawReader := dicomio.NewReader(bufioReader, binary.LittleEndian, int64(len(dataBytes)))
				r := &reader{rawReader: rawReader}
				_, _, err := r.readNativeFrames(dataset, nil, uint32(len(dataBytes)))
				if err != nil {
					b.Fatalf("benchmark failed: %v", err)
				}
			}
		})
	}
}

func buildReadNativeFramesInput(rows, cols, numFrames, samplesPerPixel int, b *testing.B) (*Dataset, []byte) {
	b.Helper()
	dataset := Dataset{
		Elements: []*Element{
			mustNewElement(tag.Rows, []int{rows}),
			mustNewElement(tag.Columns, []int{cols}),
			mustNewElement(tag.NumberOfFrames, []string{strconv.Itoa(numFrames)}),
			mustNewElement(tag.BitsAllocated, []int{16}),
			mustNewElement(tag.SamplesPerPixel, []int{samplesPerPixel}),
		},
	}
	dcmdata := bytes.Buffer{}
	dcmdata.Grow(2 * numFrames * rows * cols * samplesPerPixel)
	for fr := 0; fr < numFrames; fr++ {
		for r := 0; r < rows; r++ {
			for c := 0; c < cols; c++ {
				for pxs := 0; pxs < samplesPerPixel; pxs++ {
					if err := binary.Write(&dcmdata, binary.LittleEndian, uint16(rand.Intn(100))); err != nil {
						b.Fatalf("TestReadNativeFrames: Unable to setup test buffer")
					}
				}
			}
		}
	}

	return &dataset, dcmdata.Bytes()
}

func buildTagData(t *testing.T, tg tag.Tag) []byte {
	t.Helper()
	data := bytes.Buffer{}
	if err := binary.Write(&data, binary.LittleEndian, tg.Group); err != nil {
		t.Errorf("buildTagData: Unable to setup test buffer: %v", err)
	}
	if err := binary.Write(&data, binary.LittleEndian, tg.Element); err != nil {
		t.Errorf("buildTagData: Unable to setup test buffer: %v", err)
	}

	return data.Bytes()
}

func TestReadOWBytes_ByteOrderAndErrors(t *testing.T) {
	largeLen := 64*1024 + 4
	largeInput := make([]byte, largeLen)
	largeWantBE := make([]byte, largeLen)
	for i := 0; i < largeLen; i += 2 {
		largeInput[i] = byte((i / 2) & 0xff)
		largeInput[i+1] = byte(((i / 2) >> 8) & 0xff)
		largeWantBE[i] = largeInput[i+1]
		largeWantBE[i+1] = largeInput[i]
	}

	cases := []struct {
		name        string
		byteOrder   binary.ByteOrder
		input       []byte
		vl          uint32
		want        Value
		expectedErr error
	}{
		{
			name:      "OW LittleEndian",
			byteOrder: binary.LittleEndian,
			input:     []byte{0x01, 0x02, 0x03, 0x04, 0xaa, 0xbb},
			vl:        6,
			want:      &bytesValue{value: []byte{0x01, 0x02, 0x03, 0x04, 0xaa, 0xbb}},
		},
		{
			name:      "OW BigEndian swaps adjacent bytes to LittleEndian",
			byteOrder: binary.BigEndian,
			input:     []byte{0x01, 0x02, 0x03, 0x04, 0xaa, 0xbb},
			vl:        6,
			want:      &bytesValue{value: []byte{0x02, 0x01, 0x04, 0x03, 0xbb, 0xaa}},
		},
		{
			name:      "OW LittleEndian empty",
			byteOrder: binary.LittleEndian,
			input:     []byte{},
			vl:        0,
			want:      &bytesValue{value: []byte{}},
		},
		{
			name:      "OW BigEndian empty",
			byteOrder: binary.BigEndian,
			input:     []byte{},
			vl:        0,
			want:      &bytesValue{value: []byte{}},
		},
		{
			name:      "OW LittleEndian large",
			byteOrder: binary.LittleEndian,
			input:     largeInput,
			vl:        uint32(len(largeInput)),
			want:      &bytesValue{value: largeInput},
		},
		{
			name:      "OW BigEndian large",
			byteOrder: binary.BigEndian,
			input:     largeInput,
			vl:        uint32(len(largeInput)),
			want:      &bytesValue{value: largeWantBE},
		},
		{
			name:        "OW BigEndian odd VL error",
			byteOrder:   binary.BigEndian,
			input:       []byte{0x01, 0x02, 0x03},
			vl:          3,
			expectedErr: ErrorOWRequiresEvenVL,
		},
		{
			name:        "OW truncated at EOF (0 bytes available)",
			byteOrder:   binary.LittleEndian,
			input:       []byte{},
			vl:          4,
			expectedErr: io.EOF,
		},
		{
			name:        "OW truncated mid-stream LittleEndian",
			byteOrder:   binary.LittleEndian,
			input:       []byte{0x01, 0x02, 0x03},
			vl:          6,
			expectedErr: io.ErrUnexpectedEOF,
		},
		{
			name:        "OW truncated mid-stream BigEndian",
			byteOrder:   binary.BigEndian,
			input:       []byte{0x01, 0x02},
			vl:          4,
			expectedErr: io.ErrUnexpectedEOF,
		},
		{
			name:        "OW huge VL exceeds limit without allocating",
			byteOrder:   binary.LittleEndian,
			input:       []byte{0x01, 0x02},
			vl:          0x7ffffffe,
			expectedErr: io.ErrUnexpectedEOF,
		},
		{
			name:        "OW huge VL at EOF without allocating",
			byteOrder:   binary.BigEndian,
			input:       []byte{},
			vl:          0x7ffffffe,
			expectedErr: io.EOF,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			buf := bytes.NewReader(tc.input)
			r := &reader{
				rawReader: dicomio.NewReader(bufio.NewReader(buf), tc.byteOrder, int64(len(tc.input))),
			}
			got, err := r.readBytes(tag.OverlayData, vrraw.OtherWord, tc.vl)
			if !errors.Is(err, tc.expectedErr) {
				t.Fatalf("readBytes() unexpected error: got %v, want %v", err, tc.expectedErr)
			}
			if diff := cmp.Diff(tc.want, got, cmp.AllowUnexported(bytesValue{})); diff != "" {
				t.Errorf("readBytes() unexpected diff (-want +got):\n%s", diff)
			}
		})
	}
}

func assertNativeFramesRead[T uint8 | uint16 | uint32](
	t *testing.T,
	ds *Dataset,
	bo binary.ByteOrder,
	raw []byte,
	vl uint32,
	nFrames, samplesPerFrame int,
	want []T,
) {
	t.Helper()
	r := &reader{
		rawReader: dicomio.NewReader(bufio.NewReader(bytes.NewReader(raw)), bo, int64(len(raw))),
	}
	fc := make(chan *frame.Frame, nFrames)
	got, bytesRead, err := r.readNativeFrames(ds, fc, vl)
	close(fc)
	if err != nil {
		t.Fatalf("readNativeFrames() error: %v", err)
	}
	if bytesRead != int(vl) {
		t.Fatalf("bytesRead = %d, want %d", bytesRead, vl)
	}
	if len(got.Frames) != nFrames {
		t.Fatalf("len(Frames) = %d, want %d", len(got.Frames), nFrames)
	}
	streamed := make([]*frame.Frame, 0, nFrames)
	for f := range fc {
		streamed = append(streamed, f)
	}
	if len(streamed) != nFrames {
		t.Fatalf("streamed %d frames, want %d", len(streamed), nFrames)
	}
	for fIdx := 0; fIdx < nFrames; fIdx++ {
		if streamed[fIdx] != got.Frames[fIdx] {
			t.Fatalf("frame %d streamed pointer mismatch", fIdx)
		}
		nf := got.Frames[fIdx].NativeData.(*frame.NativeFrame[T])
		wantSlice := want[fIdx*samplesPerFrame : (fIdx+1)*samplesPerFrame]
		if diff := cmp.Diff(wantSlice, nf.RawData); diff != "" {
			t.Fatalf("frame %d data mismatch (-want +got):\n%s", fIdx, diff)
		}
	}
}

func TestReadNativeFrames_EndiannessChunkingAndStreaming(t *testing.T) {
	makeDataset := func(rows, cols, nFrames, bitsAllocated, spp int) *Dataset {
		return &Dataset{Elements: []*Element{
			mustNewElement(tag.Rows, []int{rows}),
			mustNewElement(tag.Columns, []int{cols}),
			mustNewElement(tag.NumberOfFrames, []string{strconv.Itoa(nFrames)}),
			mustNewElement(tag.BitsAllocated, []int{bitsAllocated}),
			mustNewElement(tag.SamplesPerPixel, []int{spp}),
		}}
	}

	byteOrders := []struct {
		name string
		bo   binary.ByteOrder
	}{
		{name: "LittleEndian", bo: binary.LittleEndian},
		{name: "BigEndian", bo: binary.BigEndian},
	}

	type frameShape struct {
		name                string
		rows, cols, nf, spp int
	}

	// 8-bit: small (< chunk) and large (> chunk), multi-frame, multi-sample.
	for _, boCase := range byteOrders {
		for _, sz := range []frameShape{
			{name: "small_multi_frame_multi_spp", rows: 5, cols: 7, nf: 3, spp: 3},
			{name: "large_gt_chunk", rows: 257, cols: 257, nf: 2, spp: 1},
		} {
			t.Run("uint8_"+boCase.name+"_"+sz.name, func(t *testing.T) {
				samplesPerFrame := sz.rows * sz.cols * sz.spp
				raw := make([]byte, samplesPerFrame*sz.nf)
				for i := range raw {
					raw[i] = byte((i*31 + 7) & 0xff)
				}
				want := raw
				vl := uint32(len(raw))
				if len(raw)%2 == 1 {
					raw = append(raw, 0) // DICOM even-length padding byte
					vl++
				}
				assertNativeFramesRead(t, makeDataset(sz.rows, sz.cols, sz.nf, 8, sz.spp), boCase.bo, raw, vl, sz.nf, samplesPerFrame, want)
			})
		}
	}

	// 16-bit: small (< chunk) and large (> chunk, non-multiple of chunk size), multi-frame, multi-sample, LE & BE.
	for _, boCase := range byteOrders {
		for _, sz := range []frameShape{
			{name: "small_multi_frame_multi_spp", rows: 4, cols: 6, nf: 3, spp: 3},
			{name: "large_gt_chunk_non_multiple", rows: 193, cols: 179, nf: 2, spp: 1},
		} {
			t.Run("uint16_"+boCase.name+"_"+sz.name, func(t *testing.T) {
				samplesPerFrame := sz.rows * sz.cols * sz.spp
				want := make([]uint16, samplesPerFrame*sz.nf)
				raw := make([]byte, len(want)*2)
				for i := range want {
					v := uint16((i*257 + 0x1234) & 0xffff)
					want[i] = v
					boCase.bo.PutUint16(raw[i*2:], v)
				}
				assertNativeFramesRead(t, makeDataset(sz.rows, sz.cols, sz.nf, 16, sz.spp), boCase.bo, raw, uint32(len(raw)), sz.nf, samplesPerFrame, want)
			})
		}
	}

	// 32-bit: small (< chunk) and large (> chunk, non-multiple of chunk size), multi-frame, multi-sample, LE & BE.
	for _, boCase := range byteOrders {
		for _, sz := range []frameShape{
			{name: "small_multi_frame_multi_spp", rows: 3, cols: 5, nf: 3, spp: 2},
			{name: "large_gt_chunk_non_multiple", rows: 131, cols: 137, nf: 2, spp: 1},
		} {
			t.Run("uint32_"+boCase.name+"_"+sz.name, func(t *testing.T) {
				samplesPerFrame := sz.rows * sz.cols * sz.spp
				want := make([]uint32, samplesPerFrame*sz.nf)
				raw := make([]byte, len(want)*4)
				for i := range want {
					v := uint32(i)*0x01020304 ^ 0xdeadbeef
					want[i] = v
					boCase.bo.PutUint32(raw[i*4:], v)
				}
				assertNativeFramesRead(t, makeDataset(sz.rows, sz.cols, sz.nf, 32, sz.spp), boCase.bo, raw, uint32(len(raw)), sz.nf, samplesPerFrame, want)
			})
		}
	}

	// Truncated / EOF error handling for 8, 16, and 32-bit frames.
	for _, tc := range []struct {
		name          string
		rows, cols    int
		nf            int
		bitsAllocated int
		availBytes    int
		wantErr       error
	}{
		{name: "uint8_eof", rows: 4, cols: 4, nf: 1, bitsAllocated: 8, availBytes: 0, wantErr: io.EOF},
		{name: "uint8_unexpected_eof", rows: 4, cols: 4, nf: 1, bitsAllocated: 8, availBytes: 5, wantErr: io.ErrUnexpectedEOF},
		{name: "uint8_unexpected_eof_frame_boundary", rows: 4, cols: 4, nf: 2, bitsAllocated: 8, availBytes: 16, wantErr: io.ErrUnexpectedEOF},
		{name: "uint16_eof", rows: 4, cols: 4, nf: 1, bitsAllocated: 16, availBytes: 0, wantErr: io.EOF},
		{name: "uint16_unexpected_eof_first_chunk", rows: 4, cols: 4, nf: 1, bitsAllocated: 16, availBytes: 7, wantErr: io.ErrUnexpectedEOF},
		{name: "uint16_unexpected_eof_exact_chunk_boundary", rows: 200, cols: 200, nf: 1, bitsAllocated: 16, availBytes: 64 * 1024, wantErr: io.ErrUnexpectedEOF},
		{name: "uint16_unexpected_eof_second_chunk", rows: 200, cols: 200, nf: 1, bitsAllocated: 16, availBytes: 64*1024 + 10, wantErr: io.ErrUnexpectedEOF},
		{name: "uint16_unexpected_eof_frame_boundary", rows: 4, cols: 4, nf: 2, bitsAllocated: 16, availBytes: 32, wantErr: io.ErrUnexpectedEOF},
		{name: "uint32_eof", rows: 4, cols: 4, nf: 1, bitsAllocated: 32, availBytes: 0, wantErr: io.EOF},
		{name: "uint32_unexpected_eof_first_chunk", rows: 4, cols: 4, nf: 1, bitsAllocated: 32, availBytes: 9, wantErr: io.ErrUnexpectedEOF},
		{name: "uint32_unexpected_eof_exact_chunk_boundary", rows: 140, cols: 140, nf: 1, bitsAllocated: 32, availBytes: 64 * 1024, wantErr: io.ErrUnexpectedEOF},
		{name: "uint32_unexpected_eof_second_chunk", rows: 140, cols: 140, nf: 1, bitsAllocated: 32, availBytes: 64*1024 + 12, wantErr: io.ErrUnexpectedEOF},
		{name: "uint32_unexpected_eof_frame_boundary", rows: 4, cols: 4, nf: 2, bitsAllocated: 32, availBytes: 64, wantErr: io.ErrUnexpectedEOF},
	} {
		t.Run("truncated_"+tc.name, func(t *testing.T) {
			ds := makeDataset(tc.rows, tc.cols, tc.nf, tc.bitsAllocated, 1)
			vl := uint32(tc.rows * tc.cols * tc.nf * (tc.bitsAllocated / 8))
			raw := make([]byte, tc.availBytes)
			r := &reader{
				rawReader: dicomio.NewReader(bufio.NewReader(bytes.NewReader(raw)), binary.LittleEndian, int64(len(raw))),
			}
			_, _, err := r.readNativeFrames(ds, nil, vl)
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("readNativeFrames() error = %v, want %v", err, tc.wantErr)
			}
		})
	}

	// Negative, overflowing, or uint32-truncating dimensions must return an error without panicking or OOMing.
	halfInt := 1 << (strconv.IntSize / 2)
	quarterMaxUint := 1 << (strconv.IntSize - 2)
	for _, tc := range []struct {
		name                           string
		rows, cols, nf, bitsAlloc, spp int
	}{
		{name: "negative_rows", rows: -1, cols: 4, nf: 1, bitsAlloc: 16, spp: 1},
		{name: "negative_cols", rows: 4, cols: -1, nf: 1, bitsAlloc: 16, spp: 1},
		{name: "negative_spp", rows: 4, cols: 4, nf: 1, bitsAlloc: 16, spp: -1},
		{name: "negative_frames", rows: 4, cols: 4, nf: -1, bitsAlloc: 16, spp: 1},
		{name: "negative_bits_allocated", rows: 4, cols: 4, nf: 1, bitsAlloc: -16, spp: 1},
		{name: "overflow_rows_cols_wrap_zero", rows: halfInt, cols: halfInt, nf: 1, bitsAlloc: 16, spp: 1},
		{name: "overflow_samples_wrap_zero", rows: halfInt, cols: 1, nf: 1, bitsAlloc: 16, spp: halfInt},
		{name: "overflow_bytes_to_read_nframes", rows: 1, cols: 1, nf: quarterMaxUint, bitsAlloc: 32, spp: 1},
		{name: "overflow_uint32_vl_truncation", rows: 32768, cols: 32768, nf: 1, bitsAlloc: 16, spp: 2},
		{name: "vl_zero_no_underflow", rows: 65535, cols: 65537, nf: 1, bitsAlloc: 8, spp: 1},
	} {
		t.Run("invalid_"+tc.name, func(t *testing.T) {
			ds := makeDataset(tc.rows, tc.cols, tc.nf, tc.bitsAlloc, tc.spp)
			r := &reader{
				rawReader: dicomio.NewReader(bufio.NewReader(bytes.NewReader(nil)), binary.LittleEndian, 0),
			}
			if _, _, err := r.readNativeFrames(ds, nil, 0); err == nil {
				t.Fatalf("readNativeFrames() expected error for %s, got nil", tc.name)
			}
		})
	}
}

func TestReadNativeFrames_OneBitAllocated_EdgeCases(t *testing.T) {
	t.Run("multi_frame_and_multi_sample", func(t *testing.T) {
		ds := Dataset{Elements: []*Element{
			mustNewElement(tag.Rows, []int{2}),
			mustNewElement(tag.Columns, []int{4}),
			mustNewElement(tag.NumberOfFrames, []string{"2"}),
			mustNewElement(tag.BitsAllocated, []int{1}),
			mustNewElement(tag.SamplesPerPixel, []int{2}),
		}}
		// 2 frames * (2*4*2 = 16 samples/frame = 2 bytes/frame) = 4 bytes
		data := []byte{0b10100101, 0b11110000, 0b00001111, 0b01011010}
		r := &reader{
			rawReader: dicomio.NewReader(bufio.NewReader(bytes.NewReader(data)), binary.LittleEndian, int64(len(data))),
		}
		fc := make(chan *frame.Frame, 2)
		got, bytesRead, err := r.readNativeFrames(&ds, fc, uint32(len(data)))
		close(fc)
		if err != nil {
			t.Fatalf("readNativeFrames() error: %v", err)
		}
		if bytesRead != len(data) {
			t.Fatalf("bytesRead = %d, want %d", bytesRead, len(data))
		}
		wantF0 := []int{1, 0, 1, 0, 0, 1, 0, 1, 1, 1, 1, 1, 0, 0, 0, 0}
		wantF1 := []int{0, 0, 0, 0, 1, 1, 1, 1, 0, 1, 0, 1, 1, 0, 1, 0}
		if diff := cmp.Diff(wantF0, got.Frames[0].NativeData.(*frame.NativeFrame[int]).RawData); diff != "" {
			t.Errorf("frame 0 diff (-want +got):\n%s", diff)
		}
		if diff := cmp.Diff(wantF1, got.Frames[1].NativeData.(*frame.NativeFrame[int]).RawData); diff != "" {
			t.Errorf("frame 1 diff (-want +got):\n%s", diff)
		}
		if len(fc) != 2 {
			t.Errorf("expected 2 streamed frames, got %d", len(fc))
		}
	})

	t.Run("large_multi_chunk_frame", func(t *testing.T) {
		// 512 * 1025 pixels = 524,800 bits = 65,600 bytes (> 64 KiB chunk buffer).
		rows, cols := 512, 1025
		packedLen := (rows * cols) / 8
		packed := make([]byte, packedLen)
		for i := range packed {
			packed[i] = byte((i*37 + 13) & 0xff)
		}
		ds := Dataset{Elements: []*Element{
			mustNewElement(tag.Rows, []int{rows}),
			mustNewElement(tag.Columns, []int{cols}),
			mustNewElement(tag.NumberOfFrames, []string{"1"}),
			mustNewElement(tag.BitsAllocated, []int{1}),
			mustNewElement(tag.SamplesPerPixel, []int{1}),
		}}
		r := &reader{
			rawReader: dicomio.NewReader(bufio.NewReader(bytes.NewReader(packed)), binary.LittleEndian, int64(len(packed))),
		}
		got, bytesRead, err := r.readNativeFrames(&ds, nil, uint32(len(packed)))
		if err != nil {
			t.Fatalf("readNativeFrames() error: %v", err)
		}
		if bytesRead != packedLen {
			t.Fatalf("bytesRead = %d, want %d", bytesRead, packedLen)
		}
		rawData := got.Frames[0].NativeData.(*frame.NativeFrame[int]).RawData
		if len(rawData) != rows*cols {
			t.Fatalf("len(RawData) = %d, want %d", len(rawData), rows*cols)
		}
		for byteIdx, cb := range packed {
			for bit := 0; bit < 8; bit++ {
				want := int((cb >> (7 - bit)) & 1)
				if gotBit := rawData[byteIdx*8+bit]; gotBit != want {
					t.Fatalf("bit mismatch at byte %d bit %d: got %d, want %d", byteIdx, bit, gotBit, want)
				}
			}
		}
	})

	t.Run("non_multiple_of_8_pixel_count", func(t *testing.T) {
		ds := Dataset{Elements: []*Element{
			mustNewElement(tag.Rows, []int{3}),
			mustNewElement(tag.Columns, []int{3}),
			mustNewElement(tag.NumberOfFrames, []string{"1"}),
			mustNewElement(tag.BitsAllocated, []int{1}),
			mustNewElement(tag.SamplesPerPixel, []int{1}),
		}}
		data := []byte{0xff}
		r := &reader{
			rawReader: dicomio.NewReader(bufio.NewReader(bytes.NewReader(data)), binary.LittleEndian, int64(len(data))),
		}
		if _, _, err := r.readNativeFrames(&ds, nil, uint32(len(data))); err == nil {
			t.Fatalf("expected error for non-multiple-of-8 1-bit pixel count, got nil")
		}
	})

	t.Run("truncated_eof_and_unexpected_eof", func(t *testing.T) {
		ds := Dataset{Elements: []*Element{
			mustNewElement(tag.Rows, []int{4}),
			mustNewElement(tag.Columns, []int{4}),
			mustNewElement(tag.NumberOfFrames, []string{"1"}),
			mustNewElement(tag.BitsAllocated, []int{1}),
			mustNewElement(tag.SamplesPerPixel, []int{1}),
		}}
		// Expects 2 bytes.
		rEmpty := &reader{
			rawReader: dicomio.NewReader(bufio.NewReader(bytes.NewReader(nil)), binary.LittleEndian, 0),
		}
		if _, _, err := rEmpty.readNativeFrames(&ds, nil, 2); !errors.Is(err, io.EOF) {
			t.Fatalf("empty input error = %v, want %v", err, io.EOF)
		}

		rPartial := &reader{
			rawReader: dicomio.NewReader(bufio.NewReader(bytes.NewReader([]byte{0xab})), binary.LittleEndian, 1),
		}
		if _, _, err := rPartial.readNativeFrames(&ds, nil, 2); !errors.Is(err, io.ErrUnexpectedEOF) {
			t.Fatalf("partial input error = %v, want %v", err, io.ErrUnexpectedEOF)
		}

		// Multi-chunk 1-bit frame (65,600 bytes) truncated at exact 64 KiB chunk boundary.
		dsLarge := Dataset{Elements: []*Element{
			mustNewElement(tag.Rows, []int{512}),
			mustNewElement(tag.Columns, []int{1025}),
			mustNewElement(tag.NumberOfFrames, []string{"1"}),
			mustNewElement(tag.BitsAllocated, []int{1}),
			mustNewElement(tag.SamplesPerPixel, []int{1}),
		}}
		chunkBoundary := make([]byte, 64*1024)
		rBoundary := &reader{
			rawReader: dicomio.NewReader(bufio.NewReader(bytes.NewReader(chunkBoundary)), binary.LittleEndian, int64(len(chunkBoundary))),
		}
		if _, _, err := rBoundary.readNativeFrames(&dsLarge, nil, (512*1025)/8); !errors.Is(err, io.ErrUnexpectedEOF) {
			t.Fatalf("exact chunk boundary input error = %v, want %v", err, io.ErrUnexpectedEOF)
		}

		// Multi-frame 1-bit (2 frames * 2 bytes = 4 bytes) truncated cleanly at frame boundary.
		dsTwoFrames := Dataset{Elements: []*Element{
			mustNewElement(tag.Rows, []int{4}),
			mustNewElement(tag.Columns, []int{4}),
			mustNewElement(tag.NumberOfFrames, []string{"2"}),
			mustNewElement(tag.BitsAllocated, []int{1}),
			mustNewElement(tag.SamplesPerPixel, []int{1}),
		}}
		rFrameBoundary := &reader{
			rawReader: dicomio.NewReader(bufio.NewReader(bytes.NewReader([]byte{0xaa, 0xbb})), binary.LittleEndian, 2),
		}
		if _, _, err := rFrameBoundary.readNativeFrames(&dsTwoFrames, nil, 4); !errors.Is(err, io.ErrUnexpectedEOF) {
			t.Fatalf("exact frame boundary input error = %v, want %v", err, io.ErrUnexpectedEOF)
		}
	})
}

func TestParse_TruncatedNativePixelDataAtChunkBoundary(t *testing.T) {
	cases := []struct {
		name          string
		rows, cols    int
		bitsAllocated int
		fullBytes     int
	}{
		{name: "1bit_exact_64KiB_boundary", rows: 512, cols: 1025, bitsAllocated: 1, fullBytes: (512 * 1025) / 8},
		{name: "16bit_exact_64KiB_boundary", rows: 200, cols: 200, bitsAllocated: 16, fullBytes: 200 * 200 * 2},
		{name: "32bit_exact_64KiB_boundary", rows: 140, cols: 140, bitsAllocated: 32, fullBytes: 140 * 140 * 4},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var buf bytes.Buffer
			ds := Dataset{Elements: []*Element{
				mustNewElement(tag.TransferSyntaxUID, []string{"1.2.840.10008.1.2.1"}),
				mustNewElement(tag.Rows, []int{tc.rows}),
				mustNewElement(tag.Columns, []int{tc.cols}),
				mustNewElement(tag.NumberOfFrames, []string{"1"}),
				mustNewElement(tag.BitsAllocated, []int{tc.bitsAllocated}),
				mustNewElement(tag.SamplesPerPixel, []int{1}),
			}}
			if err := Write(&buf, ds); err != nil {
				t.Fatalf("Write() header dataset failed: %v", err)
			}
			// Append Explicit VR Little Endian PixelData element header with full VL.
			vr := "OW"
			if tc.bitsAllocated <= 8 {
				vr = "OB"
			}
			var hdr [12]byte
			binary.LittleEndian.PutUint16(hdr[0:2], tag.PixelData.Group)
			binary.LittleEndian.PutUint16(hdr[2:4], tag.PixelData.Element)
			copy(hdr[4:6], vr)
			binary.LittleEndian.PutUint32(hdr[8:12], uint32(tc.fullBytes))
			buf.Write(hdr[:])

			pixelDataStart := buf.Len()
			buf.Write(make([]byte, tc.fullBytes))
			fullFile := buf.Bytes()

			// Sanity check: full untruncated file parses cleanly.
			parsed, err := Parse(bytes.NewReader(fullFile), int64(len(fullFile)), nil)
			if err != nil {
				t.Fatalf("Parse() full file failed: %v", err)
			}
			if _, err := parsed.FindElementByTag(tag.PixelData); err != nil {
				t.Fatalf("full file missing PixelData: %v", err)
			}

			// Truncate at exact 64 KiB into PixelData: Parse must return io.ErrUnexpectedEOF, never nil.
			truncated := fullFile[:pixelDataStart+64*1024]
			_, err = Parse(bytes.NewReader(truncated), int64(len(truncated)), nil)
			if !errors.Is(err, io.ErrUnexpectedEOF) {
				t.Fatalf("Parse() truncated at exact 64 KiB boundary error = %v, want %v", err, io.ErrUnexpectedEOF)
			}
		})
	}
}

func BenchmarkReadNativeFramesBitDepths(b *testing.B) {
	cases := []struct {
		name          string
		rows, cols    int
		numFrames     int
		bitsAllocated int
		bo            binary.ByteOrder
	}{
		{name: "1bit_512x512_1f", rows: 512, cols: 512, numFrames: 1, bitsAllocated: 1, bo: binary.LittleEndian},
		{name: "8bit_512x512_1f", rows: 512, cols: 512, numFrames: 1, bitsAllocated: 8, bo: binary.LittleEndian},
		{name: "16bit_LE_512x512_1f", rows: 512, cols: 512, numFrames: 1, bitsAllocated: 16, bo: binary.LittleEndian},
		{name: "16bit_BE_512x512_1f", rows: 512, cols: 512, numFrames: 1, bitsAllocated: 16, bo: binary.BigEndian},
		{name: "32bit_LE_512x512_1f", rows: 512, cols: 512, numFrames: 1, bitsAllocated: 32, bo: binary.LittleEndian},
		{name: "32bit_BE_512x512_1f", rows: 512, cols: 512, numFrames: 1, bitsAllocated: 32, bo: binary.BigEndian},
	}
	for _, tc := range cases {
		b.Run(tc.name, func(b *testing.B) {
			ds := &Dataset{Elements: []*Element{
				mustNewElement(tag.Rows, []int{tc.rows}),
				mustNewElement(tag.Columns, []int{tc.cols}),
				mustNewElement(tag.NumberOfFrames, []string{strconv.Itoa(tc.numFrames)}),
				mustNewElement(tag.BitsAllocated, []int{tc.bitsAllocated}),
				mustNewElement(tag.SamplesPerPixel, []int{1}),
			}}
			var totalBytes int
			if tc.bitsAllocated == 1 {
				totalBytes = tc.rows * tc.cols * tc.numFrames / 8
			} else {
				totalBytes = tc.rows * tc.cols * tc.numFrames * (tc.bitsAllocated / 8)
			}
			dataBytes := make([]byte, totalBytes)
			for i := range dataBytes {
				dataBytes[i] = byte(i)
			}
			bytesReader := bytes.NewReader(dataBytes)
			bufioReader := bufio.NewReader(bytesReader)
			b.ReportAllocs()
			b.SetBytes(int64(len(dataBytes)))
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				bytesReader.Reset(dataBytes)
				bufioReader.Reset(bytesReader)
				r := &reader{
					rawReader: dicomio.NewReader(bufioReader, tc.bo, int64(len(dataBytes))),
				}
				if _, _, err := r.readNativeFrames(ds, nil, uint32(len(dataBytes))); err != nil {
					b.Fatalf("readNativeFrames failed: %v", err)
				}
			}
		})
	}
}

func BenchmarkReadBytesOW(b *testing.B) {
	const payloadSize = 64 * 1024
	dataBytes := make([]byte, payloadSize)
	for i := range dataBytes {
		dataBytes[i] = byte(i)
	}
	for _, tc := range []struct {
		name string
		bo   binary.ByteOrder
	}{
		{name: "64KiB_LittleEndian", bo: binary.LittleEndian},
		{name: "64KiB_BigEndian", bo: binary.BigEndian},
	} {
		b.Run(tc.name, func(b *testing.B) {
			bytesReader := bytes.NewReader(dataBytes)
			bufioReader := bufio.NewReader(bytesReader)
			b.ReportAllocs()
			b.SetBytes(int64(len(dataBytes)))
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				bytesReader.Reset(dataBytes)
				bufioReader.Reset(bytesReader)
				r := &reader{
					rawReader: dicomio.NewReader(bufioReader, tc.bo, int64(len(dataBytes))),
				}
				if _, err := r.readBytes(tag.OverlayData, vrraw.OtherWord, uint32(len(dataBytes))); err != nil {
					b.Fatalf("readBytes failed: %v", err)
				}
			}
		})
	}
}
