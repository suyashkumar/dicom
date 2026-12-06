package dicom

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"io"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/suyashkumar/dicom/pkg/frame"
	"github.com/suyashkumar/dicom/pkg/vrraw"

	"github.com/google/go-cmp/cmp/cmpopts"

	"github.com/google/go-cmp/cmp"

	"github.com/suyashkumar/dicom/pkg/dicomio"
	"github.com/suyashkumar/dicom/pkg/tag"
	"github.com/suyashkumar/dicom/pkg/uid"
)

// TestWrite tests the write package by ensuring that it is consistent with the
// Parse implementation. In particular, it is tested by writing out known
// collections of Element and reading them back in using the Parse API and
// ensuing the read in collection is equal to the initial collection.
//
// This also serves to test that the Parse implementation is consistent with the
// Write implementation (e.g. it kinda goes both ways and covers Parse too).
func TestWrite(t *testing.T) {
	cases := []struct {
		name       string
		dataset    Dataset
		extraElems []*Element
		wantError  error
		opts       []WriteOption
		parseOpts  []ParseOption
		cmpOpts    []cmp.Option
	}{
		{
			name: "basic types",
			dataset: Dataset{Elements: []*Element{
				mustNewElement(tag.MediaStorageSOPClassUID, []string{"1.2.840.10008.5.1.4.1.1.1.2"}),
				mustNewElement(tag.MediaStorageSOPInstanceUID, []string{"1.2.3.4.5.6.7"}),
				mustNewElement(tag.TransferSyntaxUID, []string{uid.ImplicitVRLittleEndian}),
				mustNewElement(tag.PatientName, []string{"Bob", "Jones"}),
				mustNewElement(tag.Rows, []int{128}),
				mustNewElement(tag.FloatingPointValue, []float64{128.10}),
				mustNewElement(tag.DimensionIndexPointer, []int{32, 36950}),
				mustNewElement(tag.RedPaletteColorLookupTableData, []byte{0x1, 0x2, 0x3, 0x4}),
				mustNewElement(tag.SelectorSLValue, []int{-20}),
				// Some tag with an unknown VR.
				{
					Tag:                    tag.Tag{0x0019, 0x1027},
					ValueRepresentation:    tag.VRUnknown,
					RawValueRepresentation: "UN",
					ValueLength:            4,
					Value: &bytesValue{
						value: []byte{0x1, 0x2, 0x3, 0x4},
					},
				},
			}},
			wantError: nil,
		},
		{
			name: "private tag",
			dataset: Dataset{Elements: []*Element{
				mustNewElement(tag.MediaStorageSOPClassUID, []string{"1.2.840.10008.5.1.4.1.1.1.2"}),
				mustNewElement(tag.MediaStorageSOPInstanceUID, []string{"1.2.3.4.5.6.7"}),
				// We need to use an Explicit transfer syntax here or all data will be
				// read in with "UN".
				mustNewElement(tag.TransferSyntaxUID, []string{uid.ExplicitVRLittleEndian}),
				mustNewPrivateElement(tag.Tag{0x0003, 0x0010}, vrraw.ShortText, []string{"some data"}),
			}},
			wantError: nil,
		},
		{
			name: "sequence (2 Items with 2 values each)",
			dataset: Dataset{Elements: []*Element{
				mustNewElement(tag.MediaStorageSOPClassUID, []string{"1.2.840.10008.5.1.4.1.1.1.2"}),
				mustNewElement(tag.MediaStorageSOPInstanceUID, []string{"1.2.3.4.5.6.7"}),
				mustNewElement(tag.TransferSyntaxUID, []string{uid.ImplicitVRLittleEndian}),
				mustNewElement(tag.PatientName, []string{"Bob", "Jones"}),
				makeSequenceElement(tag.AddOtherSequence, [][]*Element{
					// Item 1.
					{
						{
							Tag:                    tag.PatientName,
							ValueRepresentation:    tag.VRStringList,
							RawValueRepresentation: "PN",
							Value: &stringsValue{
								value: []string{"Bob", "Jones"},
							},
						},
						{
							Tag:                    tag.Rows,
							ValueRepresentation:    tag.VRUInt16List,
							RawValueRepresentation: "US",
							Value: &intsValue{
								value: []int{100},
							},
						},
					},
					// Item 2.
					{
						{
							Tag:                    tag.PatientName,
							ValueRepresentation:    tag.VRStringList,
							RawValueRepresentation: "PN",
							Value: &stringsValue{
								value: []string{"Bob", "Jones"},
							},
						},
						{
							Tag:                    tag.Rows,
							ValueRepresentation:    tag.VRUInt16List,
							RawValueRepresentation: "US",
							Value: &intsValue{
								value: []int{100},
							},
						},
					},
				}),
			}},
			wantError: nil,
		},
		{
			name: "sequence (2 Items with 2 values each) - skip vr verification",
			dataset: Dataset{Elements: []*Element{
				mustNewElement(tag.MediaStorageSOPClassUID, []string{"1.2.840.10008.5.1.4.1.1.1.2"}),
				mustNewElement(tag.MediaStorageSOPInstanceUID, []string{"1.2.3.4.5.6.7"}),
				mustNewElement(tag.TransferSyntaxUID, []string{uid.ImplicitVRLittleEndian}),
				mustNewElement(tag.PatientName, []string{"Bob", "Jones"}),
				makeSequenceElement(tag.AddOtherSequence, [][]*Element{
					// Item 1.
					{
						{
							Tag:                    tag.PatientName,
							ValueRepresentation:    tag.VRStringList,
							RawValueRepresentation: "PN",
							Value: &stringsValue{
								value: []string{"Bob", "Jones"},
							},
						},
						{
							Tag:                    tag.Rows,
							ValueRepresentation:    tag.VRUInt16List,
							RawValueRepresentation: "US",
							Value: &intsValue{
								value: []int{100},
							},
						},
					},
					// Item 2.
					{
						{
							Tag:                    tag.PatientName,
							ValueRepresentation:    tag.VRStringList,
							RawValueRepresentation: "PN",
							Value: &stringsValue{
								value: []string{"Bob", "Jones"},
							},
						},
						{
							Tag:                    tag.Rows,
							ValueRepresentation:    tag.VRUInt16List,
							RawValueRepresentation: "US",
							Value: &intsValue{
								value: []int{100},
							},
						},
					},
				}),
			}},
			wantError: nil,
			opts:      []WriteOption{SkipVRVerification()},
		},
		{
			name: "nested sequences",
			dataset: Dataset{Elements: []*Element{
				mustNewElement(tag.MediaStorageSOPClassUID, []string{"1.2.840.10008.5.1.4.1.1.1.2"}),
				mustNewElement(tag.MediaStorageSOPInstanceUID, []string{"1.2.3.4.5.6.7"}),
				mustNewElement(tag.TransferSyntaxUID, []string{uid.ImplicitVRLittleEndian}),
				mustNewElement(tag.PatientName, []string{"Bob", "Jones"}),
				makeSequenceElement(tag.AddOtherSequence, [][]*Element{
					// Item 1.
					{
						{
							Tag:                    tag.PatientName,
							ValueRepresentation:    tag.VRStringList,
							RawValueRepresentation: "PN",
							Value: &stringsValue{
								value: []string{"Bob", "Jones"},
							},
						},
						// Nested Sequence.
						makeSequenceElement(tag.AnatomicRegionSequence, [][]*Element{
							{
								{
									Tag:                    tag.PatientName,
									ValueRepresentation:    tag.VRStringList,
									RawValueRepresentation: "PN",
									Value: &stringsValue{
										value: []string{"Bob", "Jones"},
									},
								},
							},
						}),
					},
				}),
			}},
			wantError: nil,
		},
		{
			name: "nested sequences - without VR verification",
			dataset: Dataset{Elements: []*Element{
				mustNewElement(tag.MediaStorageSOPClassUID, []string{"1.2.840.10008.5.1.4.1.1.1.2"}),
				mustNewElement(tag.MediaStorageSOPInstanceUID, []string{"1.2.3.4.5.6.7"}),
				mustNewElement(tag.TransferSyntaxUID, []string{uid.ImplicitVRLittleEndian}),
				mustNewElement(tag.PatientName, []string{"Bob", "Jones"}),
				makeSequenceElement(tag.AddOtherSequence, [][]*Element{
					// Item 1.
					{
						{
							Tag:                    tag.PatientName,
							ValueRepresentation:    tag.VRStringList,
							RawValueRepresentation: "PN",
							Value: &stringsValue{
								value: []string{"Bob", "Jones"},
							},
						},
						// Nested Sequence.
						makeSequenceElement(tag.AnatomicRegionSequence, [][]*Element{
							{
								{
									Tag:                    tag.PatientName,
									ValueRepresentation:    tag.VRStringList,
									RawValueRepresentation: "PN",
									Value: &stringsValue{
										value: []string{"Bob", "Jones"},
									},
								},
							},
						}),
					},
				}),
			}},
			wantError: nil,
			opts:      []WriteOption{SkipVRVerification()},
		},
		{
			name: "without transfer syntax",
			dataset: Dataset{Elements: []*Element{
				mustNewElement(tag.MediaStorageSOPClassUID, []string{"1.2.840.10008.5.1.4.1.1.1.2"}),
				mustNewElement(tag.MediaStorageSOPInstanceUID, []string{"1.2.3.4.5.6.7"}),
				mustNewElement(tag.PatientName, []string{"Bob", "Jones"}),
				mustNewElement(tag.Rows, []int{128}),
				mustNewElement(tag.FloatingPointValue, []float64{128.10}),
			}},
			wantError: ErrorElementNotFound,
		},
		{
			name: "without transfer syntax with DefaultMissingTransferSyntax",
			dataset: Dataset{Elements: []*Element{
				mustNewElement(tag.MediaStorageSOPClassUID, []string{"1.2.840.10008.5.1.4.1.1.1.2"}),
				mustNewElement(tag.MediaStorageSOPInstanceUID, []string{"1.2.3.4.5.6.7"}),
				mustNewElement(tag.PatientName, []string{"Bob", "Jones"}),
				mustNewElement(tag.Rows, []int{128}),
				mustNewElement(tag.FloatingPointValue, []float64{128.10}),
			}},
			// This gets inserted if DefaultMissingTransferSyntax is provided:
			extraElems: []*Element{mustNewElement(tag.TransferSyntaxUID, []string{uid.ImplicitVRLittleEndian})},
			wantError:  nil,
			opts:       []WriteOption{DefaultMissingTransferSyntax()},
		},
		{
			name: "native PixelData: 8bit",
			dataset: Dataset{Elements: []*Element{
				mustNewElement(tag.MediaStorageSOPClassUID, []string{"1.2.840.10008.5.1.4.1.1.1.2"}),
				mustNewElement(tag.MediaStorageSOPInstanceUID, []string{"1.2.3.4.5.6.7"}),
				mustNewElement(tag.TransferSyntaxUID, []string{uid.ImplicitVRLittleEndian}),
				mustNewElement(tag.Rows, []int{2}),
				mustNewElement(tag.Columns, []int{2}),
				mustNewElement(tag.BitsAllocated, []int{8}),
				mustNewElement(tag.NumberOfFrames, []string{"1"}),
				mustNewElement(tag.SamplesPerPixel, []int{1}),
				mustNewElement(tag.PixelData, PixelDataInfo{
					IsEncapsulated: false,
					Frames: []*frame.Frame{
						{
							Encapsulated: false,
							NativeData: &frame.NativeFrame[uint8]{
								InternalBitsPerSample:   8,
								InternalRows:            2,
								InternalCols:            2,
								InternalSamplesPerPixel: 1,
								RawData:                 []uint8{1, 2, 3, 4},
							},
						},
					},
				}),
				mustNewElement(tag.FloatingPointValue, []float64{128.10}),
				mustNewElement(tag.DimensionIndexPointer, []int{32, 36950}),
			}},
			wantError: nil,
		},
		{
			name: "native PixelData: 16bit",
			dataset: Dataset{Elements: []*Element{
				mustNewElement(tag.MediaStorageSOPClassUID, []string{"1.2.840.10008.5.1.4.1.1.1.2"}),
				mustNewElement(tag.MediaStorageSOPInstanceUID, []string{"1.2.3.4.5.6.7"}),
				mustNewElement(tag.TransferSyntaxUID, []string{uid.ImplicitVRLittleEndian}),
				mustNewElement(tag.Rows, []int{2}),
				mustNewElement(tag.Columns, []int{2}),
				mustNewElement(tag.BitsAllocated, []int{16}),
				mustNewElement(tag.NumberOfFrames, []string{"1"}),
				mustNewElement(tag.SamplesPerPixel, []int{1}),
				mustNewElement(tag.PixelData, PixelDataInfo{
					IsEncapsulated: false,
					Frames: []*frame.Frame{
						{
							Encapsulated: false,
							NativeData: &frame.NativeFrame[uint16]{
								InternalBitsPerSample:   16,
								InternalRows:            2,
								InternalCols:            2,
								InternalSamplesPerPixel: 1,
								RawData:                 []uint16{1, 2, 3, 4},
							},
						},
					},
				}),
			}},
			wantError: nil,
		},
		{
			name: "native PixelData: 32bit",
			dataset: Dataset{Elements: []*Element{
				mustNewElement(tag.MediaStorageSOPClassUID, []string{"1.2.840.10008.5.1.4.1.1.1.2"}),
				mustNewElement(tag.MediaStorageSOPInstanceUID, []string{"1.2.3.4.5.6.7"}),
				mustNewElement(tag.TransferSyntaxUID, []string{uid.ImplicitVRLittleEndian}),
				mustNewElement(tag.Rows, []int{2}),
				mustNewElement(tag.Columns, []int{2}),
				mustNewElement(tag.BitsAllocated, []int{32}),
				mustNewElement(tag.NumberOfFrames, []string{"1"}),
				mustNewElement(tag.SamplesPerPixel, []int{1}),
				mustNewElement(tag.PixelData, PixelDataInfo{
					IsEncapsulated: false,
					Frames: []*frame.Frame{
						{
							Encapsulated: false,
							NativeData: &frame.NativeFrame[uint32]{
								InternalBitsPerSample:   32,
								InternalRows:            2,
								InternalCols:            2,
								InternalSamplesPerPixel: 1,
								RawData:                 []uint32{1, 2, 3, 4},
							},
						},
					},
				}),
			}},
			wantError: nil,
		},
		{
			name: "native PixelData: 2 SamplesPerPixel, 2 frames",
			dataset: Dataset{Elements: []*Element{
				mustNewElement(tag.MediaStorageSOPClassUID, []string{"1.2.840.10008.5.1.4.1.1.1.2"}),
				mustNewElement(tag.MediaStorageSOPInstanceUID, []string{"1.2.3.4.5.6.7"}),
				mustNewElement(tag.TransferSyntaxUID, []string{uid.ImplicitVRLittleEndian}),
				mustNewElement(tag.Rows, []int{2}),
				mustNewElement(tag.Columns, []int{2}),
				mustNewElement(tag.BitsAllocated, []int{32}),
				mustNewElement(tag.NumberOfFrames, []string{"2"}),
				mustNewElement(tag.SamplesPerPixel, []int{2}),
				mustNewElement(tag.PixelData, PixelDataInfo{
					IsEncapsulated: false,
					Frames: []*frame.Frame{
						{
							Encapsulated: false,
							NativeData: &frame.NativeFrame[uint32]{
								InternalBitsPerSample:   32,
								InternalRows:            2,
								InternalCols:            2,
								InternalSamplesPerPixel: 2,
								RawData:                 []uint32{1, 1, 2, 2, 3, 3, 4, 4},
							},
						},
						{
							Encapsulated: false,
							NativeData: &frame.NativeFrame[uint32]{
								InternalBitsPerSample:   32,
								InternalRows:            2,
								InternalCols:            2,
								InternalSamplesPerPixel: 2,
								RawData:                 []uint32{5, 1, 2, 2, 3, 3, 4, 5},
							},
						},
					},
				}),
			}},
			wantError: nil,
		},
		{
			name: "encapsulated PixelData",
			dataset: Dataset{Elements: []*Element{
				mustNewElement(tag.MediaStorageSOPClassUID, []string{"1.2.840.10008.5.1.4.1.1.1.2"}),
				mustNewElement(tag.MediaStorageSOPInstanceUID, []string{"1.2.3.4.5.6.7"}),
				mustNewElement(tag.TransferSyntaxUID, []string{uid.ExplicitVRLittleEndian}),
				mustNewElement(tag.BitsAllocated, []int{8}),
				setUndefinedLength(&Element{
					Tag:                 tag.PixelData,
					ValueRepresentation: tag.VRPixelData,
					// Encapsulated should always have OB VR, but mustNewElement would make it OW.
					RawValueRepresentation: "OB",
					Value: mustNewValue(PixelDataInfo{
						IsEncapsulated: true,
						Frames: []*frame.Frame{
							{
								Encapsulated:     true,
								EncapsulatedData: frame.EncapsulatedFrame{Data: []byte{1, 2, 3, 4}},
							},
						},
					}),
				}),
				mustNewElement(tag.FloatingPointValue, []float64{128.10}),
				mustNewElement(tag.DimensionIndexPointer, []int{32, 36950}),
			}},
			wantError: nil,
		},
		{
			name: "encapsulated PixelData: multiframe",
			dataset: Dataset{Elements: []*Element{
				mustNewElement(tag.MediaStorageSOPClassUID, []string{"1.2.840.10008.5.1.4.1.1.1.2"}),
				mustNewElement(tag.MediaStorageSOPInstanceUID, []string{"1.2.3.4.5.6.7"}),
				mustNewElement(tag.TransferSyntaxUID, []string{uid.ImplicitVRLittleEndian}),
				mustNewElement(tag.BitsAllocated, []int{8}),
				setUndefinedLength(mustNewElement(tag.PixelData, PixelDataInfo{
					IsEncapsulated: true,
					Frames: []*frame.Frame{
						{
							Encapsulated:     true,
							EncapsulatedData: frame.EncapsulatedFrame{Data: []byte{1, 2, 3, 4}},
						},
						{
							Encapsulated:     true,
							EncapsulatedData: frame.EncapsulatedFrame{Data: []byte{1, 2, 3, 8}},
						},
					},
				})),
				mustNewElement(tag.FloatingPointValue, []float64{128.10}),
				mustNewElement(tag.DimensionIndexPointer, []int{32, 36950}),
			}},
			wantError: nil,
		},
		{
			name: "native_PixelData_2samples_2frames_BigEndian",
			dataset: Dataset{Elements: []*Element{
				mustNewElement(tag.MediaStorageSOPClassUID, []string{"1.2.840.10008.5.1.4.1.1.1.2"}),
				mustNewElement(tag.MediaStorageSOPInstanceUID, []string{"1.2.3.4.5.6.7"}),
				mustNewElement(tag.TransferSyntaxUID, []string{uid.ExplicitVRBigEndian}),
				mustNewElement(tag.Rows, []int{2}),
				mustNewElement(tag.Columns, []int{2}),
				mustNewElement(tag.BitsAllocated, []int{32}),
				mustNewElement(tag.NumberOfFrames, []string{"2"}),
				mustNewElement(tag.SamplesPerPixel, []int{2}),
				mustNewElement(tag.PixelData, PixelDataInfo{
					IsEncapsulated: false,
					Frames: []*frame.Frame{
						{
							Encapsulated: false,
							NativeData: &frame.NativeFrame[uint32]{
								InternalBitsPerSample:   32,
								InternalRows:            2,
								InternalCols:            2,
								InternalSamplesPerPixel: 2,
								RawData:                 []uint32{1, 1, 2, 2, 3, 3, 4, 4},
							},
						},
						{
							Encapsulated: false,
							NativeData: &frame.NativeFrame[uint32]{
								InternalBitsPerSample:   32,
								InternalRows:            2,
								InternalCols:            2,
								InternalSamplesPerPixel: 2,
								RawData:                 []uint32{5, 1, 2, 2, 3, 3, 4, 5},
							},
						},
					},
				}),
			}},
			wantError: nil,
		},
		{
			name: "native_PixelData_odd_bytes",
			dataset: Dataset{Elements: []*Element{
				mustNewElement(tag.MediaStorageSOPClassUID, []string{"1.2.840.10008.5.1.4.1.1.1.2"}),
				mustNewElement(tag.MediaStorageSOPInstanceUID, []string{"1.2.3.4.5.6.7"}),
				mustNewElement(tag.TransferSyntaxUID, []string{uid.ImplicitVRLittleEndian}),
				mustNewElement(tag.Rows, []int{1}),
				mustNewElement(tag.Columns, []int{3}),
				mustNewElement(tag.BitsAllocated, []int{8}),
				mustNewElement(tag.NumberOfFrames, []string{"1"}),
				mustNewElement(tag.SamplesPerPixel, []int{1}),
				mustNewElement(tag.PixelData, PixelDataInfo{
					IsEncapsulated: false,
					Frames: []*frame.Frame{
						{
							Encapsulated: false,
							NativeData: &frame.NativeFrame[uint8]{
								InternalBitsPerSample:   8,
								InternalRows:            1,
								InternalCols:            3,
								InternalSamplesPerPixel: 1,
								RawData:                 []uint8{1, 2, 3},
							},
						},
					},
				}),
			}},
			wantError: nil,
		},
		{
			name: "PixelData with IntentionallyUnprocessed=true",
			dataset: Dataset{Elements: []*Element{
				mustNewElement(tag.MediaStorageSOPClassUID, []string{"1.2.840.10008.5.1.4.1.1.1.2"}),
				mustNewElement(tag.MediaStorageSOPInstanceUID, []string{"1.2.3.4.5.6.7"}),
				mustNewElement(tag.TransferSyntaxUID, []string{uid.ImplicitVRLittleEndian}),
				mustNewElement(tag.BitsAllocated, []int{8}),
				mustNewElement(tag.FloatingPointValue, []float64{128.10}),
				mustNewElement(tag.DimensionIndexPointer, []int{32, 36950}),
				mustNewElement(tag.PixelData, PixelDataInfo{
					IntentionallyUnprocessed: true,
					UnprocessedValueData:     []byte{1, 2, 3, 4},
					IsEncapsulated:           false,
				}),
			}},
			parseOpts: []ParseOption{SkipProcessingPixelDataValue()},
			wantError: nil,
		},
		{
			name: "Native PixelData with IntentionallySkipped=true",
			dataset: Dataset{Elements: []*Element{
				mustNewElement(tag.MediaStorageSOPClassUID, []string{"1.2.840.10008.5.1.4.1.1.1.2"}),
				mustNewElement(tag.MediaStorageSOPInstanceUID, []string{"1.2.3.4.5.6.7"}),
				mustNewElement(tag.TransferSyntaxUID, []string{uid.ImplicitVRLittleEndian}),
				mustNewElement(tag.BitsAllocated, []int{8}),
				mustNewElement(tag.FloatingPointValue, []float64{128.10}),
				mustNewElement(tag.PixelData, PixelDataInfo{
					IntentionallySkipped: true,
					IsEncapsulated:       false,
				}),
			}},
			parseOpts: []ParseOption{SkipPixelData()},
			wantError: nil,
		},
		{
			name: "Encapsulated PixelData with IntentionallySkipped=true",
			dataset: Dataset{Elements: []*Element{
				mustNewElement(tag.MediaStorageSOPClassUID, []string{"1.2.840.10008.5.1.4.1.1.1.2"}),
				mustNewElement(tag.MediaStorageSOPInstanceUID, []string{"1.2.3.4.5.6.7"}),
				mustNewElement(tag.TransferSyntaxUID, []string{uid.ImplicitVRLittleEndian}),
				mustNewElement(tag.BitsAllocated, []int{8}),
				mustNewElement(tag.FloatingPointValue, []float64{128.10}),
				setUndefinedLength(mustNewElement(tag.PixelData, PixelDataInfo{
					IntentionallySkipped: true,
					IsEncapsulated:       true,
				})),
			}},
			parseOpts: []ParseOption{SkipPixelData()},
			wantError: nil,
		},
		{
			name: "deflated transfer syntax returns error",
			dataset: Dataset{Elements: []*Element{
				mustNewElement(tag.MediaStorageSOPClassUID, []string{"1.2.840.10008.5.1.4.1.1.1.2"}),
				mustNewElement(tag.MediaStorageSOPInstanceUID, []string{"1.2.3.4.5.6.7"}),
				mustNewElement(tag.TransferSyntaxUID, []string{uid.DeflatedExplicitVRLittleEndian}),
				mustNewElement(tag.BitsAllocated, []int{8}),
				mustNewElement(tag.FloatingPointValue, []float64{128.10}),
				setUndefinedLength(mustNewElement(tag.PixelData, PixelDataInfo{
					IntentionallySkipped: true,
					IsEncapsulated:       true,
				})),
			}},
			parseOpts: []ParseOption{SkipPixelData()}, wantError: errorDeflatedTransferSyntaxUnsupported,
		},
		{
			name: "nested unknown sequences",
			dataset: Dataset{Elements: []*Element{
				mustNewElement(tag.MediaStorageSOPClassUID, []string{"1.2.840.10008.5.1.4.1.1.1.13"}),
				mustNewElement(tag.MediaStorageSOPInstanceUID, []string{"1.2.3.4.5.6.7"}),
				mustNewElement(tag.TransferSyntaxUID, []string{uid.ImplicitVRLittleEndian}),
				mustNewElement(tag.PatientName, []string{"Bob", "Jones"}),
				makeUNSequenceElement(tag.Tag{0x0019, 0x1027}, [][]*Element{
					// Item 1.
					{
						{
							Tag:                    tag.Tag{0x0019, 0x1028},
							ValueRepresentation:    tag.VRUnknown,
							RawValueRepresentation: "UN",
							Value: &bytesValue{
								value: []byte{0x1, 0x2, 0x3, 0x4},
							},
						},
						// Nested Sequence.
						makeUNSequenceElement(tag.Tag{0x0019, 0x1029}, [][]*Element{
							{
								{
									Tag:                    tag.PatientName,
									ValueRepresentation:    tag.VRStringList,
									RawValueRepresentation: "PN",
									Value: &stringsValue{
										value: []string{"Bob", "Jones"},
									},
								},
							},
						}),
					},
				}),
			}},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			file, err := os.CreateTemp("", "write_test.dcm")
			if err != nil {
				t.Fatalf("Unexpected error when creating tempfile: %v", err)
			}
			if err = Write(file, tc.dataset, tc.opts...); !errors.Is(err, tc.wantError) {
				t.Fatalf("Write(%v): unexpected error. got: %v, want: %v", tc.dataset, err, tc.wantError)
			}
			file.Close()
			// If we expect an error, we do not need to continue to check the value of the written data, so we continue to the next test case.
			if tc.wantError != nil {
				return
			}
			// Read the data back in and check for equality to the tc.dataset:
			f, err := os.Open(file.Name())
			if err != nil {
				t.Fatalf("Unexpected error opening file %s: %v", file.Name(), err)
			}
			info, err := f.Stat()
			if err != nil {
				t.Fatalf("Unexpected error state file: %s: %v", file.Name(), err)
			}

			readDS, err := Parse(f, info.Size(), nil, tc.parseOpts...)
			if err != nil {
				t.Errorf("Parse of written file, unexpected error: %v", err)
			}

			wantElems := append(tc.dataset.Elements, tc.extraElems...)

			cmpOpts := []cmp.Option{
				cmp.AllowUnexported(allValues...),
				cmpopts.IgnoreFields(Element{}, "ValueLength"),
				cmpopts.IgnoreSliceElements(func(e *Element) bool { return e.Tag == tag.FileMetaInformationGroupLength }),
				cmpopts.SortSlices(func(x, y *Element) bool { return x.Tag.Compare(y.Tag) == 1 }),
			}
			cmpOpts = append(cmpOpts, tc.cmpOpts...)

			if diff := cmp.Diff(
				wantElems,
				readDS.Elements,
				cmpOpts...,
			); diff != "" {
				t.Errorf("Reading back written dataset led to unexpected diff from source data: %s", diff)
			}
		})
	}
}

func TestVerifyVR(t *testing.T) {
	cases := []struct {
		name    string
		tg      tag.Tag
		inVR    string
		wantVR  string
		wantErr bool
		opts    writeOptSet
	}{
		{
			name:    "wrong vr",
			tg:      tag.FileMetaInformationGroupLength,
			inVR:    "OB",
			wantVR:  "",
			wantErr: true,
		},
		{
			name:    "no vr",
			tg:      tag.FileMetaInformationGroupLength,
			inVR:    "",
			wantVR:  "UL",
			wantErr: false,
		},
		{
			name: "made up tag",
			tg: tag.Tag{
				Group:   0x9999,
				Element: 0x9999,
			},
			inVR:    "",
			wantVR:  "UN",
			wantErr: false,
		},
		{
			name: "private element",
			tg: tag.Tag{
				Group:   0x0003,
				Element: 0x0010,
			},
			inVR:    "DA",
			wantVR:  "DA",
			wantErr: false,
		},
		{
			name:    "skip validation - wrong vr",
			tg:      tag.PatientName,
			inVR:    "DS",
			wantVR:  "DS",
			wantErr: false,
			opts: writeOptSet{
				skipVRVerification: true,
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			vr, err := verifyVROrDefault(tc.tg, tc.inVR, tc.opts)
			if (err != nil && !tc.wantErr) || (err == nil && tc.wantErr) {
				t.Errorf("verifyVROrDefault(%v, %v), got err: %v but want err: %v", tc.tg, tc.inVR, err, tc.wantErr)
			}
			if vr != tc.wantVR {
				t.Errorf("verifyVROrDefault(%v, %v): unexpected vr. got: %v, want: %v", tc.tg, tc.inVR, vr, tc.wantVR)
			}
		})
	}
}

func TestVerifyValueType(t *testing.T) {
	cases := []struct {
		name      string
		tg        tag.Tag
		value     Value
		vr        string
		wantError bool
	}{
		{
			name:      "valid",
			tg:        tag.FileMetaInformationGroupLength,
			value:     mustNewValue([]int{128}),
			vr:        "UL",
			wantError: false,
		},
		{
			name:      "invalid vr",
			tg:        tag.FileMetaInformationGroupLength,
			value:     mustNewValue([]int{128}),
			vr:        "NA",
			wantError: true,
		},
		{
			name:      "wrong valueType",
			tg:        tag.FileMetaInformationGroupLength,
			value:     mustNewValue([]string{"str"}),
			vr:        "UL",
			wantError: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := verifyValueType(tc.tg, tc.value, tc.vr)
			if (err != nil && !tc.wantError) || (err == nil && tc.wantError) {
				t.Errorf("verifyValueType(%v, %v, %v), got err: %v but want err: %v", tc.tg, tc.value, tc.vr, err, tc.wantError)
			}
		})
	}
}

func TestWriteFloats(t *testing.T) {
	// TODO: add additional cases
	cases := []struct {
		name         string
		value        Value
		vr           string
		expectedData []byte
		expectedErr  error
	}{
		{
			name:  "float64s",
			value: &floatsValue{value: []float64{20.1019, 21.212}},
			vr:    "FD",
			// TODO: improve test expectation
			expectedData: []byte{0x60, 0x76, 0x4f, 0x1e, 0x16, 0x1a, 0x34, 0x40, 0x83, 0xc0, 0xca, 0xa1, 0x45, 0x36, 0x35, 0x40},
			expectedErr:  nil,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			buf := bytes.Buffer{}
			w := dicomio.NewWriter(&buf, binary.LittleEndian, false)
			err := writeFloats(w, tc.value, tc.vr)
			if err != tc.expectedErr {
				t.Errorf("writeFloats(%v, %s) returned unexpected err. got: %v, want: %v", tc.value, tc.vr, err, tc.expectedErr)
			}
			if diff := cmp.Diff(tc.expectedData, buf.Bytes()); diff != "" {
				t.Errorf("writeFloats(%v, %s) wrote unexpected data. diff: %s", tc.value, tc.vr, diff)
				t.Errorf("% x", buf.Bytes())
			}
		})
	}

}

func TestWriteOtherWord(t *testing.T) {
	// TODO: add additional cases
	cases := []struct {
		name         string
		value        []byte
		vr           string
		expectedData []byte
		expectedErr  error
	}{
		{
			name:         "OtherWord",
			value:        []byte{0x1, 0x2, 0x3, 0x4},
			vr:           "OW",
			expectedData: []byte{0x1, 0x2, 0x3, 0x4},
			expectedErr:  nil,
		},
		{
			name:         "OtherBytes",
			value:        []byte{0x1, 0x2, 0x3, 0x4},
			vr:           "OB",
			expectedData: []byte{0x1, 0x2, 0x3, 0x4},
			expectedErr:  nil,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			buf := bytes.Buffer{}
			w := dicomio.NewWriter(&buf, binary.LittleEndian, false)
			err := writeBytes(w, tc.value, tc.vr)
			if err != tc.expectedErr {
				t.Errorf("writeBytes(%v, %s) returned unexpected err. got: %v, want: %v", tc.value, tc.vr, err, tc.expectedErr)
			}
			if diff := cmp.Diff(tc.expectedData, buf.Bytes()); diff != "" {
				t.Errorf("writeBytes(%v, %s) wrote unexpected data. diff: %s", tc.value, tc.vr, diff)
				t.Errorf("% x", buf.Bytes())
			}
		})
	}

}

func setUndefinedLength(e *Element) *Element {
	e.ValueLength = tag.VLUndefinedLength
	return e
}

// TestWriteElement tests a dataset written using writer.WriteElement can be parsed into an identical dataset using NewParser.
func TestWriteElement(t *testing.T) {
	writeDS := Dataset{Elements: []*Element{
		mustNewElement(tag.MediaStorageSOPClassUID, []string{"1.2.840.10008.5.1.4.1.1.1.2"}),
		mustNewElement(tag.MediaStorageSOPInstanceUID, []string{"1.2.3.4.5.6.7"}),
		mustNewElement(tag.TransferSyntaxUID, []string{uid.ImplicitVRLittleEndian}),
		mustNewElement(tag.PatientName, []string{"Bob", "Jones"}),
		mustNewElement(tag.Rows, []int{128}),
		mustNewElement(tag.FloatingPointValue, []float64{128.10}),
		mustNewElement(tag.DimensionIndexPointer, []int{32, 36950}),
		mustNewElement(tag.RedPaletteColorLookupTableData, []byte{0x1, 0x2, 0x3, 0x4}),
	}}

	buf := bytes.Buffer{}
	w, err := NewWriter(&buf)
	if err != nil {
		t.Fatalf("NewWriter() returned unexpected error: %v", err)
	}
	w.SetTransferSyntax(binary.LittleEndian, true)

	for _, e := range writeDS.Elements {
		err := w.WriteElement(e)
		if err != nil {
			t.Errorf("error in writing element %s: %s", e.String(), err.Error())
		}
	}

	p, err := NewParser(&buf, int64(buf.Len()), nil, SkipMetadataReadOnNewParserInit())
	if err != nil {
		t.Fatalf("failed to create parser: %v", err)
	}

	for _, writtenElem := range writeDS.Elements {
		readElem, err := p.Next()
		if err != nil {
			t.Errorf("error in reading element %s: %s", readElem.String(), err.Error())
		}

		if diff := cmp.Diff(writtenElem, readElem, cmp.AllowUnexported(allValues...), cmpopts.IgnoreFields(Element{}, "ValueLength")); diff != "" {
			t.Errorf("unexpected diff in element: %s", diff)
		}
	}
}

func TestWrite_OverrideMissingTransferSyntax(t *testing.T) {
	dsWithMissingTS := Dataset{Elements: []*Element{
		mustNewElement(tag.MediaStorageSOPClassUID, []string{"1.2.840.10008.5.1.4.1.1.1.2"}),
		mustNewElement(tag.MediaStorageSOPInstanceUID, []string{"1.2.3.4.5.6.7"}),
		mustNewElement(tag.PatientName, []string{"Bob", "Jones"}),
		mustNewElement(tag.Rows, []int{128}),
		mustNewElement(tag.FloatingPointValue, []float64{128.10}),
		mustNewElement(tag.DimensionIndexPointer, []int{32, 36950}),
		mustNewElement(tag.RedPaletteColorLookupTableData, []byte{0x1, 0x2, 0x3, 0x4}),
	}}

	cases := []struct {
		name                   string
		overrideTransferSyntax string
	}{
		{
			name:                   "Little Endian Implicit",
			overrideTransferSyntax: "1.2.840.10008.1.2",
		},
		{
			name:                   "Little Endian Explicit",
			overrideTransferSyntax: "1.2.840.10008.1.2.1",
		},
		{
			name:                   "Big Endian Explicit",
			overrideTransferSyntax: "1.2.840.10008.1.2.2",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Write out dicom with OverrideMissingTransferSyntax option.
			writtenDICOM := &bytes.Buffer{}
			if err := Write(writtenDICOM, dsWithMissingTS, OverrideMissingTransferSyntax(tc.overrideTransferSyntax)); err != nil {
				t.Errorf("Write(OverrideMissingTransferSyntax(%v)) returned unexpected error: %v", tc.overrideTransferSyntax, err)
			}

			// Read dataset back in to ensure no roundtrip errors, and also
			// check that the written out transfer syntax tag matches.
			parsedDS, err := ParseUntilEOF(writtenDICOM, nil)
			if err != nil {
				t.Fatalf("ParseUntilEOF returned unexpected error when reading written dataset back in: %v", err)
			}
			tsElem, err := parsedDS.FindElementByTag(tag.TransferSyntaxUID)
			if err != nil {
				t.Fatalf("unable to find transfer syntax uid element in written dataset: %v", err)
			}
			tsVal, ok := tsElem.Value.GetValue().([]string)
			if !ok {
				t.Fatalf("TransferSyntaxUID tag was not of type []")
			}
			if len(tsVal) != 1 {
				t.Errorf("TransferSyntaxUID []string contained more than one element unexpectedly: %v", tsVal)
			}
			if tsVal[0] != tc.overrideTransferSyntax {
				t.Errorf("TransferSyntaxUID in written dicom did not contain the override transfer syntax value. got: %v, want: %v", tsVal[0], tc.overrideTransferSyntax)
			}
		})
	}
}

type customNativeFrame struct {
	rows            int
	cols            int
	samplesPerPixel int
	bitsPerSample   int
	rawData         any
}

func (c *customNativeFrame) Rows() int                                   { return c.rows }
func (c *customNativeFrame) Cols() int                                   { return c.cols }
func (c *customNativeFrame) SamplesPerPixel() int                        { return c.samplesPerPixel }
func (c *customNativeFrame) BitsPerSample() int                          { return c.bitsPerSample }
func (c *customNativeFrame) GetPixel(x, y int) ([]int, error)            { return nil, nil }
func (c *customNativeFrame) RawDataSlice() any                           { return c.rawData }
func (c *customNativeFrame) Equals(frame.INativeFrame) bool              { return false }
func (c *customNativeFrame) GetImage() (image.Image, error)              { return nil, nil }
func (c *customNativeFrame) IsEncapsulated() bool                        { return false }
func (c *customNativeFrame) GetNativeFrame() (frame.INativeFrame, error) { return c, nil }
func (c *customNativeFrame) GetEncapsulatedFrame() (*frame.EncapsulatedFrame, error) {
	return nil, frame.ErrorFrameTypeNotPresent
}

type countingWriter struct {
	buf       bytes.Buffer
	writeCnt  int
	failAfter int // if > 0, fail once writeCnt >= failAfter
	failErr   error
}

func (c *countingWriter) Write(p []byte) (int, error) {
	if c.failAfter > 0 && c.writeCnt >= c.failAfter {
		return 0, c.failErr
	}
	c.writeCnt++
	return c.buf.Write(p)
}

func TestWriteNativePixelData_RoundTripAndChunking(t *testing.T) {
	transferSyntaxes := []struct {
		name string
		uid  string
	}{
		{name: "ImplicitVRLittleEndian", uid: uid.ImplicitVRLittleEndian},
		{name: "ExplicitVRLittleEndian", uid: uid.ExplicitVRLittleEndian},
		{name: "ExplicitVRBigEndian", uid: uid.ExplicitVRBigEndian},
	}

	for _, ts := range transferSyntaxes {
		t.Run(ts.name+"/8bit_multiframe_multisample_odd_padding", func(t *testing.T) {
			// 3 frames * 1x3 pixels * 1 sample = 9 bytes (odd -> padded to 10 bytes)
			ds := Dataset{Elements: []*Element{
				mustNewElement(tag.MediaStorageSOPClassUID, []string{"1.2.840.10008.5.1.4.1.1.1.2"}),
				mustNewElement(tag.MediaStorageSOPInstanceUID, []string{"1.2.3.4.5.6.7"}),
				mustNewElement(tag.TransferSyntaxUID, []string{ts.uid}),
				mustNewElement(tag.Rows, []int{1}),
				mustNewElement(tag.Columns, []int{3}),
				mustNewElement(tag.BitsAllocated, []int{8}),
				mustNewElement(tag.NumberOfFrames, []string{"3"}),
				mustNewElement(tag.SamplesPerPixel, []int{1}),
				mustNewElement(tag.PixelData, PixelDataInfo{
					Frames: []*frame.Frame{
						{NativeData: &frame.NativeFrame[uint8]{InternalBitsPerSample: 8, InternalRows: 1, InternalCols: 3, InternalSamplesPerPixel: 1, RawData: []uint8{10, 20, 30}}},
						{NativeData: &frame.NativeFrame[uint8]{InternalBitsPerSample: 8, InternalRows: 1, InternalCols: 3, InternalSamplesPerPixel: 1, RawData: []uint8{40, 50, 60}}},
						{NativeData: &frame.NativeFrame[uint8]{InternalBitsPerSample: 8, InternalRows: 1, InternalCols: 3, InternalSamplesPerPixel: 1, RawData: []uint8{70, 80, 90}}},
					},
				}),
			}}
			var buf bytes.Buffer
			if err := Write(&buf, ds); err != nil {
				t.Fatalf("Write failed: %v", err)
			}
			got, err := ParseUntilEOF(&buf, nil)
			if err != nil {
				t.Fatalf("ParseUntilEOF failed: %v", err)
			}
			pdElem, err := got.FindElementByTag(tag.PixelData)
			if err != nil {
				t.Fatalf("FindElementByTag(PixelData) failed: %v", err)
			}
			if pdElem.ValueLength != 10 {
				t.Errorf("PixelData ValueLength = %d, want 10 (9 + 1 pad)", pdElem.ValueLength)
			}
			wantPD := MustGetPixelDataInfo(ds.Elements[len(ds.Elements)-1].Value)
			gotPD := MustGetPixelDataInfo(pdElem.Value)
			if diff := cmp.Diff(wantPD, gotPD, cmp.AllowUnexported(allValues...)); diff != "" {
				t.Errorf("PixelData mismatch:\n%s", diff)
			}
		})

		t.Run(ts.name+"/16bit_large_chunked_multisample", func(t *testing.T) {
			// 2 frames * 128x128 * 3 spp * 2 bytes = 196,608 bytes (spans multiple 32KB chunks)
			rows, cols, spp := 128, 128, 3
			frameSamples := rows * cols * spp
			f1 := make([]uint16, frameSamples)
			f2 := make([]uint16, frameSamples)
			for i := range f1 {
				f1[i] = uint16((i*37 + 13) & 0xffff)
				f2[i] = uint16((i*53 + 7) & 0xffff)
			}
			ds := Dataset{Elements: []*Element{
				mustNewElement(tag.MediaStorageSOPClassUID, []string{"1.2.840.10008.5.1.4.1.1.1.2"}),
				mustNewElement(tag.MediaStorageSOPInstanceUID, []string{"1.2.3.4.5.6.7"}),
				mustNewElement(tag.TransferSyntaxUID, []string{ts.uid}),
				mustNewElement(tag.Rows, []int{rows}),
				mustNewElement(tag.Columns, []int{cols}),
				mustNewElement(tag.BitsAllocated, []int{16}),
				mustNewElement(tag.NumberOfFrames, []string{"2"}),
				mustNewElement(tag.SamplesPerPixel, []int{spp}),
				mustNewElement(tag.PixelData, PixelDataInfo{
					Frames: []*frame.Frame{
						{NativeData: &frame.NativeFrame[uint16]{InternalBitsPerSample: 16, InternalRows: rows, InternalCols: cols, InternalSamplesPerPixel: spp, RawData: f1}},
						{NativeData: &frame.NativeFrame[uint16]{InternalBitsPerSample: 16, InternalRows: rows, InternalCols: cols, InternalSamplesPerPixel: spp, RawData: f2}},
					},
				}),
			}}
			var buf bytes.Buffer
			if err := Write(&buf, ds); err != nil {
				t.Fatalf("Write failed: %v", err)
			}
			got, err := ParseUntilEOF(&buf, nil)
			if err != nil {
				t.Fatalf("ParseUntilEOF failed: %v", err)
			}
			pdElem, err := got.FindElementByTag(tag.PixelData)
			if err != nil {
				t.Fatalf("FindElementByTag(PixelData) failed: %v", err)
			}
			wantPD := MustGetPixelDataInfo(ds.Elements[len(ds.Elements)-1].Value)
			gotPD := MustGetPixelDataInfo(pdElem.Value)
			if len(gotPD.Frames) != len(wantPD.Frames) {
				t.Fatalf("got %d frames, want %d", len(gotPD.Frames), len(wantPD.Frames))
			}
			for i := range wantPD.Frames {
				wantRaw := wantPD.Frames[i].NativeData.RawDataSlice().([]uint16)
				gotRaw := gotPD.Frames[i].NativeData.RawDataSlice().([]uint16)
				if !slices.Equal(wantRaw, gotRaw) {
					t.Fatalf("frame %d pixel data mismatch", i)
				}
			}
		})

		t.Run(ts.name+"/32bit_large_chunked", func(t *testing.T) {
			// 1 frame * 128x128 * 1 spp * 4 bytes = 65,536 bytes (spans 2 chunks)
			rows, cols, spp := 128, 128, 1
			f1 := make([]uint32, rows*cols*spp)
			for i := range f1 {
				f1[i] = uint32(i)*0x01020304 + 0x11223344
			}
			ds := Dataset{Elements: []*Element{
				mustNewElement(tag.MediaStorageSOPClassUID, []string{"1.2.840.10008.5.1.4.1.1.1.2"}),
				mustNewElement(tag.MediaStorageSOPInstanceUID, []string{"1.2.3.4.5.6.7"}),
				mustNewElement(tag.TransferSyntaxUID, []string{ts.uid}),
				mustNewElement(tag.Rows, []int{rows}),
				mustNewElement(tag.Columns, []int{cols}),
				mustNewElement(tag.BitsAllocated, []int{32}),
				mustNewElement(tag.NumberOfFrames, []string{"1"}),
				mustNewElement(tag.SamplesPerPixel, []int{spp}),
				mustNewElement(tag.PixelData, PixelDataInfo{
					Frames: []*frame.Frame{
						{NativeData: &frame.NativeFrame[uint32]{InternalBitsPerSample: 32, InternalRows: rows, InternalCols: cols, InternalSamplesPerPixel: spp, RawData: f1}},
					},
				}),
			}}
			var buf bytes.Buffer
			if err := Write(&buf, ds); err != nil {
				t.Fatalf("Write failed: %v", err)
			}
			got, err := ParseUntilEOF(&buf, nil)
			if err != nil {
				t.Fatalf("ParseUntilEOF failed: %v", err)
			}
			pdElem, err := got.FindElementByTag(tag.PixelData)
			if err != nil {
				t.Fatalf("FindElementByTag(PixelData) failed: %v", err)
			}
			wantPD := MustGetPixelDataInfo(ds.Elements[len(ds.Elements)-1].Value)
			gotPD := MustGetPixelDataInfo(pdElem.Value)
			if len(gotPD.Frames) != len(wantPD.Frames) {
				t.Fatalf("got %d frames, want %d", len(gotPD.Frames), len(wantPD.Frames))
			}
			for i := range wantPD.Frames {
				wantRaw := wantPD.Frames[i].NativeData.RawDataSlice().([]uint32)
				gotRaw := gotPD.Frames[i].NativeData.RawDataSlice().([]uint32)
				if !slices.Equal(wantRaw, gotRaw) {
					t.Fatalf("frame %d pixel data mismatch", i)
				}
			}
		})
	}
}

func TestWriteNativePixelData_EdgeCasesAndErrors(t *testing.T) {
	t.Run("zero_frames_no_panic", func(t *testing.T) {
		var buf bytes.Buffer
		w, err := NewWriter(&buf)
		if err != nil {
			t.Fatalf("NewWriter failed: %v", err)
		}
		w.SetTransferSyntax(binary.LittleEndian, false)
		elem := mustNewElement(tag.PixelData, PixelDataInfo{IsEncapsulated: false, Frames: nil})
		if err := w.WriteElement(elem); err != nil {
			t.Fatalf("WriteElement with 0 frames returned error: %v", err)
		}
		// Explicit OW header is 12 bytes with VL=0.
		if buf.Len() != 12 {
			t.Fatalf("got %d bytes, want 12", buf.Len())
		}
		if vl := binary.LittleEndian.Uint32(buf.Bytes()[8:12]); vl != 0 {
			t.Fatalf("got VL=%d, want 0", vl)
		}
	})

	t.Run("custom_INativeFrame_fallback", func(t *testing.T) {
		var buf bytes.Buffer
		w, err := NewWriter(&buf)
		if err != nil {
			t.Fatalf("NewWriter failed: %v", err)
		}
		w.SetTransferSyntax(binary.BigEndian, false)
		elem := mustNewElement(tag.PixelData, PixelDataInfo{
			Frames: []*frame.Frame{
				{NativeData: &customNativeFrame{rows: 1, cols: 2, samplesPerPixel: 1, bitsPerSample: 16, rawData: []uint16{0x0102, 0x0304}}},
			},
		})
		if err := w.WriteElement(elem); err != nil {
			t.Fatalf("WriteElement with custom INativeFrame failed: %v", err)
		}
		wantPayload := []byte{0x01, 0x02, 0x03, 0x04}
		if got := buf.Bytes()[12:]; !bytes.Equal(got, wantPayload) {
			t.Fatalf("got payload %x, want %x", got, wantPayload)
		}
	})

	t.Run("unprocessed_write_error_propagated", func(t *testing.T) {
		sentinel := errors.New("disk full")
		cw := &countingWriter{failAfter: 1, failErr: sentinel} // allow header, fail on payload
		w, err := NewWriter(cw)
		if err != nil {
			t.Fatalf("NewWriter failed: %v", err)
		}
		w.SetTransferSyntax(binary.LittleEndian, false)
		elem := mustNewElement(tag.PixelData, PixelDataInfo{
			IntentionallyUnprocessed: true,
			UnprocessedValueData:     []byte{1, 2, 3, 4},
		})
		if err := w.WriteElement(elem); !errors.Is(err, sentinel) {
			t.Fatalf("got err=%v, want %v", err, sentinel)
		}
	})

	errCases := []struct {
		name    string
		info    PixelDataInfo
		wantErr error
	}{
		{
			name: "short_uint8_slice",
			info: PixelDataInfo{Frames: []*frame.Frame{
				{NativeData: &frame.NativeFrame[uint8]{InternalBitsPerSample: 8, InternalRows: 2, InternalCols: 2, InternalSamplesPerPixel: 1, RawData: []uint8{1, 2}}},
			}},
		},
		{
			name: "short_uint16_slice",
			info: PixelDataInfo{Frames: []*frame.Frame{
				{NativeData: &frame.NativeFrame[uint16]{InternalBitsPerSample: 16, InternalRows: 2, InternalCols: 2, InternalSamplesPerPixel: 1, RawData: []uint16{1, 2, 3}}},
			}},
		},
		{
			name: "short_uint32_slice",
			info: PixelDataInfo{Frames: []*frame.Frame{
				{NativeData: &frame.NativeFrame[uint32]{InternalBitsPerSample: 32, InternalRows: 2, InternalCols: 2, InternalSamplesPerPixel: 2, RawData: []uint32{1, 2, 3}}},
			}},
		},
		{
			name: "wrong_slice_type_8bit",
			info: PixelDataInfo{Frames: []*frame.Frame{
				{NativeData: &frame.NativeFrame[uint16]{InternalBitsPerSample: 8, InternalRows: 1, InternalCols: 1, InternalSamplesPerPixel: 1, RawData: []uint16{1}}},
			}},
		},
		{
			name: "wrong_slice_type_16bit",
			info: PixelDataInfo{Frames: []*frame.Frame{
				{NativeData: &frame.NativeFrame[uint8]{InternalBitsPerSample: 16, InternalRows: 1, InternalCols: 1, InternalSamplesPerPixel: 1, RawData: []uint8{1}}},
			}},
		},
		{
			name: "wrong_slice_type_32bit",
			info: PixelDataInfo{Frames: []*frame.Frame{
				{NativeData: &frame.NativeFrame[uint16]{InternalBitsPerSample: 32, InternalRows: 1, InternalCols: 1, InternalSamplesPerPixel: 1, RawData: []uint16{1}}},
			}},
		},
		{
			name: "unsupported_bits_per_sample",
			info: PixelDataInfo{Frames: []*frame.Frame{
				{NativeData: &frame.NativeFrame[uint16]{InternalBitsPerSample: 24, InternalRows: 1, InternalCols: 1, InternalSamplesPerPixel: 1, RawData: []uint16{1}}},
			}},
			wantErr: ErrorUnsupportedBitsPerSample,
		},
		{
			name: "nil_frame",
			info: PixelDataInfo{Frames: []*frame.Frame{nil}},
		},
		{
			name: "nil_native_data",
			info: PixelDataInfo{Frames: []*frame.Frame{{Encapsulated: false, NativeData: nil}}},
		},
	}

	for _, tc := range errCases {
		t.Run(tc.name, func(t *testing.T) {
			var buf bytes.Buffer
			w, err := NewWriter(&buf)
			if err != nil {
				t.Fatalf("NewWriter failed: %v", err)
			}
			w.SetTransferSyntax(binary.LittleEndian, false)
			err = w.WriteElement(mustNewElement(tag.PixelData, tc.info))
			if err == nil {
				t.Fatalf("expected error, got nil")
			}
			if tc.wantErr != nil && !errors.Is(err, tc.wantErr) {
				t.Fatalf("got err=%v, want %v", err, tc.wantErr)
			}
			if buf.Len() != 0 {
				t.Fatalf("expected 0 bytes written on validation error, got %d bytes", buf.Len())
			}
		})
	}
}

func TestWriteEncapsulatedPixelData_OffsetsAndOddFrameError(t *testing.T) {
	t.Run("with_basic_offset_table", func(t *testing.T) {
		ds := Dataset{Elements: []*Element{
			mustNewElement(tag.MediaStorageSOPClassUID, []string{"1.2.840.10008.5.1.4.1.1.1.2"}),
			mustNewElement(tag.MediaStorageSOPInstanceUID, []string{"1.2.3.4.5.6.7"}),
			mustNewElement(tag.TransferSyntaxUID, []string{uid.ExplicitVRLittleEndian}),
			mustNewElement(tag.BitsAllocated, []int{8}),
			setUndefinedLength(&Element{
				Tag:                    tag.PixelData,
				ValueRepresentation:    tag.VRPixelData,
				RawValueRepresentation: "OB",
				Value: mustNewValue(PixelDataInfo{
					IsEncapsulated: true,
					Offsets:        []uint32{0, 12},
					Frames: []*frame.Frame{
						{Encapsulated: true, EncapsulatedData: frame.EncapsulatedFrame{Data: []byte{0xFF, 0xD8, 0xFF, 0xD9}}},
						{Encapsulated: true, EncapsulatedData: frame.EncapsulatedFrame{Data: []byte{0xFF, 0xD8, 0x00, 0xD9}}},
					},
				}),
			}),
		}}
		var buf bytes.Buffer
		if err := Write(&buf, ds); err != nil {
			t.Fatalf("Write failed: %v", err)
		}
		// Verify Basic Offset Table bytes appear on the wire:
		// Item tag (fffe,e000), VL=8, offset[0]=0, offset[1]=12 (LE).
		wantBOT := []byte{
			0xfe, 0xff, 0x00, 0xe0,
			0x08, 0x00, 0x00, 0x00,
			0x00, 0x00, 0x00, 0x00,
			0x0c, 0x00, 0x00, 0x00,
		}
		if !bytes.Contains(buf.Bytes(), wantBOT) {
			t.Fatalf("encoded output did not contain expected Basic Offset Table bytes %x", wantBOT)
		}
		got, err := ParseUntilEOF(&buf, nil)
		if err != nil {
			t.Fatalf("ParseUntilEOF failed: %v", err)
		}
		pdElem, err := got.FindElementByTag(tag.PixelData)
		if err != nil {
			t.Fatalf("FindElementByTag failed: %v", err)
		}
		gotPD := MustGetPixelDataInfo(pdElem.Value)
		if len(gotPD.Frames) != 2 {
			t.Fatalf("got %d frames, want 2", len(gotPD.Frames))
		}
		if !bytes.Equal(gotPD.Frames[0].EncapsulatedData.Data, []byte{0xFF, 0xD8, 0xFF, 0xD9}) ||
			!bytes.Equal(gotPD.Frames[1].EncapsulatedData.Data, []byte{0xFF, 0xD8, 0x00, 0xD9}) {
			t.Fatalf("encapsulated frame data mismatch: %+v", gotPD.Frames)
		}
	})

	t.Run("odd_encapsulated_frame_emits_no_header", func(t *testing.T) {
		var buf bytes.Buffer
		w, err := NewWriter(&buf)
		if err != nil {
			t.Fatalf("NewWriter failed: %v", err)
		}
		w.SetTransferSyntax(binary.LittleEndian, false)
		elem := setUndefinedLength(&Element{
			Tag:                    tag.PixelData,
			ValueRepresentation:    tag.VRPixelData,
			RawValueRepresentation: "OB",
			Value: mustNewValue(PixelDataInfo{
				IsEncapsulated: true,
				Frames: []*frame.Frame{
					{Encapsulated: true, EncapsulatedData: frame.EncapsulatedFrame{Data: []byte{1, 2, 3}}},
				},
			}),
		})
		if err := w.WriteElement(elem); err == nil {
			t.Fatalf("expected error for odd-length encapsulated frame, got nil")
		}
		if buf.Len() != 0 {
			t.Fatalf("expected 0 bytes written before validation error, got %d", buf.Len())
		}
	})
}

func TestWriteOtherWordAndBytes(t *testing.T) {
	t.Run("OW_even_LE_and_BE", func(t *testing.T) {
		data := []byte{0x01, 0x02, 0x03, 0x04, 0xAA, 0xBB}
		for _, bo := range []binary.ByteOrder{binary.LittleEndian, binary.BigEndian} {
			var buf bytes.Buffer
			w := dicomio.NewWriter(&buf, bo, false)
			if err := writeOtherWordString(w, data); err != nil {
				t.Fatalf("writeOtherWordString failed: %v", err)
			}
			if !bytes.Equal(buf.Bytes(), data) {
				t.Fatalf("got %x, want %x", buf.Bytes(), data)
			}
		}
	})

	t.Run("OW_odd_returns_error_and_writes_nothing", func(t *testing.T) {
		var buf bytes.Buffer
		w, err := NewWriter(&buf)
		if err != nil {
			t.Fatalf("NewWriter failed: %v", err)
		}
		w.SetTransferSyntax(binary.LittleEndian, false)
		elem := mustNewElement(tag.RedPaletteColorLookupTableData, []byte{0x01, 0x02, 0x03})
		if err := w.WriteElement(elem); !errors.Is(err, ErrorOWRequiresEvenVL) {
			t.Fatalf("got err=%v, want %v", err, ErrorOWRequiresEvenVL)
		}
		if buf.Len() != 0 {
			t.Fatalf("expected 0 bytes written on odd OW error, got %d", buf.Len())
		}
	})

	t.Run("OB_odd_pads_zero_and_even_VL", func(t *testing.T) {
		var buf bytes.Buffer
		w, err := NewWriter(&buf)
		if err != nil {
			t.Fatalf("NewWriter failed: %v", err)
		}
		w.SetTransferSyntax(binary.LittleEndian, false)
		elem := &Element{
			Tag:                    tag.FileMetaInformationVersion,
			ValueRepresentation:    tag.VRBytes,
			RawValueRepresentation: vrraw.OtherByte,
			Value:                  &bytesValue{value: []byte{0x01, 0x02, 0x03}},
		}
		if err := w.WriteElement(elem); err != nil {
			t.Fatalf("WriteElement(OB odd) failed: %v", err)
		}
		// Header: 12 bytes (explicit OB), VL=4, payload: 01 02 03 00
		if buf.Len() != 16 {
			t.Fatalf("got %d bytes, want 16", buf.Len())
		}
		if vl := binary.LittleEndian.Uint32(buf.Bytes()[8:12]); vl != 4 {
			t.Fatalf("got VL=%d, want 4", vl)
		}
		if !bytes.Equal(buf.Bytes()[12:], []byte{0x01, 0x02, 0x03, 0x00}) {
			t.Fatalf("got payload %x, want 01020300", buf.Bytes()[12:])
		}
	})
}

func TestWriteStrings_PaddingAndMultiValue(t *testing.T) {
	cases := []struct {
		name   string
		values []string
		vr     string
		want   []byte
	}{
		{
			name:   "empty",
			values: nil,
			vr:     vrraw.PersonName,
			want:   nil,
		},
		{
			name:   "single_even_PN",
			values: []string{"ABCD"},
			vr:     vrraw.PersonName,
			want:   []byte("ABCD"),
		},
		{
			name:   "single_odd_PN_space_pad",
			values: []string{"ABC"},
			vr:     vrraw.PersonName,
			want:   []byte("ABC "),
		},
		{
			name:   "single_odd_UI_null_pad",
			values: []string{"1.2.3"},
			vr:     vrraw.UniqueIdentifier,
			want:   []byte{'1', '.', '2', '.', '3', 0x00},
		},
		{
			name:   "single_even_UI_no_pad",
			values: []string{"1.2.34"},
			vr:     vrraw.UniqueIdentifier,
			want:   []byte("1.2.34"),
		},
		{
			name:   "multi_value_odd_DS_space_pad",
			values: []string{"1.0", "2.0", "3.0"},
			vr:     vrraw.DecimalString,
			want:   []byte("1.0\\2.0\\3.0 "),
		},
		{
			name:   "multi_value_even_CS_no_pad",
			values: []string{"ORIG", "PRIM"},
			vr:     vrraw.CodeString,
			want:   []byte("ORIG\\PRIM "), // 4+1+4 = 9 -> padded to 10
		},
		{
			name:   "multi_value_even_exact",
			values: []string{"AB", "CDE"},
			vr:     vrraw.CodeString,
			want:   []byte("AB\\CDE"), // 2+1+3 = 6 -> even
		},
		{
			name:   "multi_value_UI_null_pad",
			values: []string{"1.2", "3.4"},
			vr:     vrraw.UniqueIdentifier,
			want:   []byte{'1', '.', '2', '\\', '3', '.', '4', 0x00},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var buf bytes.Buffer
			w := dicomio.NewWriter(&buf, binary.LittleEndian, false)
			if err := writeStrings(w, tc.values, tc.vr); err != nil {
				t.Fatalf("writeStrings failed: %v", err)
			}
			if !bytes.Equal(buf.Bytes(), tc.want) {
				t.Fatalf("got %q (%x), want %q (%x)", buf.Bytes(), buf.Bytes(), tc.want, tc.want)
			}
			if gotLen := stringsEncodedLen(tc.values); gotLen != len(tc.want) {
				t.Fatalf("stringsEncodedLen = %d, want %d", gotLen, len(tc.want))
			}
		})
	}

	t.Run("large_multi_value_roundtrip", func(t *testing.T) {
		vals := make([]string, 1000)
		for i := range vals {
			vals[i] = fmt.Sprintf("%d.5", i)
		}
		ds := Dataset{Elements: []*Element{
			mustNewElement(tag.MediaStorageSOPClassUID, []string{"1.2.840.10008.5.1.4.1.1.1.2"}),
			mustNewElement(tag.MediaStorageSOPInstanceUID, []string{"1.2.3.4.5.6.7"}),
			mustNewElement(tag.TransferSyntaxUID, []string{uid.ExplicitVRLittleEndian}),
			mustNewElement(tag.ImagePositionPatient, vals),
		}}
		var buf bytes.Buffer
		if err := Write(&buf, ds); err != nil {
			t.Fatalf("Write failed: %v", err)
		}
		got, err := ParseUntilEOF(&buf, nil)
		if err != nil {
			t.Fatalf("ParseUntilEOF failed: %v", err)
		}
		elem, err := got.FindElementByTag(tag.ImagePositionPatient)
		if err != nil {
			t.Fatalf("FindElementByTag failed: %v", err)
		}
		if diff := cmp.Diff(vals, MustGetStrings(elem.Value)); diff != "" {
			t.Fatalf("round-trip mismatch:\n%s", diff)
		}
	})
}

func TestWriteBufferingAndFlush(t *testing.T) {
	ds := Dataset{Elements: []*Element{
		mustNewElement(tag.MediaStorageSOPClassUID, []string{"1.2.840.10008.5.1.4.1.1.1.2"}),
		mustNewElement(tag.MediaStorageSOPInstanceUID, []string{"1.2.3.4.5.6.7"}),
		mustNewElement(tag.TransferSyntaxUID, []string{uid.ExplicitVRLittleEndian}),
		mustNewElement(tag.PatientName, []string{"Bob", "Jones"}),
		mustNewElement(tag.Rows, []int{128}),
		mustNewElement(tag.Columns, []int{128}),
		mustNewElement(tag.FloatingPointValue, []float64{128.10}),
	}}

	t.Run("Write_buffers_small_dataset_into_single_flush", func(t *testing.T) {
		cw := &countingWriter{}
		if err := Write(cw, ds); err != nil {
			t.Fatalf("Write failed: %v", err)
		}
		if cw.writeCnt != 1 {
			t.Errorf("expected buffered Write to issue 1 underlying Write call, got %d", cw.writeCnt)
		}
		if _, err := ParseUntilEOF(&cw.buf, nil); err != nil {
			t.Fatalf("ParseUntilEOF failed: %v", err)
		}
	})

	t.Run("Write_propagates_flush_error", func(t *testing.T) {
		sentinel := errors.New("flush failed")
		fw := &alwaysFailWriter{err: sentinel}
		if err := Write(fw, ds); !errors.Is(err, sentinel) {
			t.Fatalf("got err=%v, want %v", err, sentinel)
		}
	})

	t.Run("NewWriter_WriteElement_writes_immediately_without_flush", func(t *testing.T) {
		cw := &countingWriter{}
		w, err := NewWriter(cw)
		if err != nil {
			t.Fatalf("NewWriter failed: %v", err)
		}
		w.SetTransferSyntax(binary.LittleEndian, false)
		if err := w.WriteElement(mustNewElement(tag.Rows, []int{64})); err != nil {
			t.Fatalf("WriteElement failed: %v", err)
		}
		if cw.buf.Len() != 10 { // 8-byte header + 2-byte US value
			t.Fatalf("expected immediate 10 bytes written, got %d", cw.buf.Len())
		}
	})
}

type alwaysFailWriter struct {
	err error
}

func (a *alwaysFailWriter) Write([]byte) (int, error) {
	return 0, a.err
}

func TestEncodeElementHeader_SingleWriteCall(t *testing.T) {
	cases := []struct {
		name     string
		bo       binary.ByteOrder
		implicit bool
		tg       tag.Tag
		vr       string
		vl       uint32
		wantLen  int
	}{
		{"implicit_LE", binary.LittleEndian, true, tag.Rows, vrraw.UnsignedShort, 2, 8},
		{"implicit_BE", binary.BigEndian, true, tag.Rows, vrraw.UnsignedShort, 2, 8},
		{"explicit_short_LE", binary.LittleEndian, false, tag.Rows, vrraw.UnsignedShort, 2, 8},
		{"explicit_short_BE", binary.BigEndian, false, tag.Rows, vrraw.UnsignedShort, 2, 8},
		{"explicit_long_LE", binary.LittleEndian, false, tag.PixelData, vrraw.OtherWord, 1024, 12},
		{"explicit_long_BE", binary.BigEndian, false, tag.PixelData, vrraw.OtherWord, 1024, 12},
		{"explicit_sequence_LE", binary.LittleEndian, false, tag.AddOtherSequence, vrraw.Sequence, 0, 12},
		{"seq_item_delim", binary.LittleEndian, false, tag.ItemDelimitationItem, "", 0, 8},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cw := &countingWriter{}
			w := dicomio.NewWriter(cw, tc.bo, tc.implicit)
			if err := encodeElementHeader(w, tc.tg, tc.vr, tc.vl); err != nil {
				t.Fatalf("encodeElementHeader failed: %v", err)
			}
			if cw.writeCnt != 1 {
				t.Errorf("expected 1 Write call for packed header, got %d", cw.writeCnt)
			}
			if cw.buf.Len() != tc.wantLen {
				t.Errorf("got %d bytes, want %d", cw.buf.Len(), tc.wantLen)
			}
		})
	}
}

func TestWriteTestdataRoundTrip(t *testing.T) {
	files := []struct {
		path      string
		opts      []WriteOption
		parseOpts []ParseOption
	}{
		{path: "testdata/1.dcm", opts: []WriteOption{SkipVRVerification()}},
		{path: "testdata/4.dcm", parseOpts: []ParseOption{SkipProcessingPixelDataValue()}},
		{path: "testdata/5.dcm"},
	}
	for _, tc := range files {
		t.Run(tc.path, func(t *testing.T) {
			ds, err := ParseFile(tc.path, nil, tc.parseOpts...)
			if err != nil {
				t.Fatalf("ParseFile(%s) failed: %v", tc.path, err)
			}
			var buf bytes.Buffer
			if err := Write(&buf, ds, tc.opts...); err != nil {
				t.Fatalf("Write(%s) failed: %v", tc.path, err)
			}
			got, err := ParseUntilEOF(&buf, nil, tc.parseOpts...)
			if err != nil {
				t.Fatalf("ParseUntilEOF(%s) failed: %v", tc.path, err)
			}

			// Compare PixelData directly via Value.Equals (avoids reflection overhead of cmp.Diff on large pixel slices).
			wantPD, err := ds.FindElementByTag(tag.PixelData)
			if err != nil {
				t.Fatalf("FindElementByTag(PixelData) on source failed: %v", err)
			}
			gotPD, err := got.FindElementByTag(tag.PixelData)
			if err != nil {
				t.Fatalf("FindElementByTag(PixelData) on round-trip failed: %v", err)
			}
			if !wantPD.Value.Equals(gotPD.Value) {
				t.Fatalf("PixelData round-trip mismatch for %s", tc.path)
			}

			cmpOpts := []cmp.Option{
				cmp.AllowUnexported(allValues...),
				cmpopts.IgnoreFields(Element{}, "ValueLength"),
				cmpopts.IgnoreSliceElements(func(e *Element) bool {
					return e.Tag == tag.FileMetaInformationGroupLength || e.Tag == tag.PixelData
				}),
				cmpopts.SortSlices(func(x, y *Element) bool { return x.Tag.Compare(y.Tag) == 1 }),
			}
			if diff := cmp.Diff(ds.Elements, got.Elements, cmpOpts...); diff != "" {
				t.Errorf("round-trip mismatch for %s:\n%s", tc.path, diff)
			}
		})
	}
}

func BenchmarkWrite(b *testing.B) {
	fileCases := []struct {
		name string
		path string
		opts []WriteOption
	}{
		{name: "1.dcm", path: "testdata/1.dcm", opts: []WriteOption{SkipVRVerification()}},
		{name: "4.dcm", path: "testdata/4.dcm"},
		{name: "5.dcm", path: "testdata/5.dcm"},
	}

	for _, tc := range fileCases {
		ds, err := ParseFile(tc.path, nil)
		if err != nil {
			b.Fatalf("ParseFile(%s) failed: %v", tc.path, err)
		}
		var sizeBuf bytes.Buffer
		if err := Write(&sizeBuf, ds, tc.opts...); err != nil {
			b.Fatalf("Write(%s) warmup failed: %v", tc.path, err)
		}
		totalBytes := int64(sizeBuf.Len())

		b.Run(tc.name+"/Discard", func(b *testing.B) {
			b.SetBytes(totalBytes)
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				if err := Write(io.Discard, ds, tc.opts...); err != nil {
					b.Fatal(err)
				}
			}
		})

		b.Run(tc.name+"/File", func(b *testing.B) {
			f, err := os.OpenFile(os.DevNull, os.O_WRONLY, 0)
			if err != nil {
				b.Skipf("unable to open %s: %v", os.DevNull, err)
			}
			defer f.Close()
			b.SetBytes(totalBytes)
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				if err := Write(f, ds, tc.opts...); err != nil {
					b.Fatal(err)
				}
			}
		})
	}

	b.Run("OW_1MB", func(b *testing.B) {
		payload := make([]byte, 1024*1024)
		for i := range payload {
			payload[i] = byte(i)
		}
		ds := Dataset{Elements: []*Element{
			mustNewElement(tag.MediaStorageSOPClassUID, []string{"1.2.840.10008.5.1.4.1.1.1.2"}),
			mustNewElement(tag.MediaStorageSOPInstanceUID, []string{"1.2.3.4.5.6.7"}),
			mustNewElement(tag.TransferSyntaxUID, []string{uid.ExplicitVRLittleEndian}),
			mustNewElement(tag.RedPaletteColorLookupTableData, payload),
		}}
		b.SetBytes(int64(len(payload)))
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			if err := Write(io.Discard, ds); err != nil {
				b.Fatal(err)
			}
		}
	})

	b.Run("Strings_1000", func(b *testing.B) {
		vals := make([]string, 1000)
		for i := range vals {
			vals[i] = strings.Repeat("1", 4) + ".25"
		}
		ds := Dataset{Elements: []*Element{
			mustNewElement(tag.MediaStorageSOPClassUID, []string{"1.2.840.10008.5.1.4.1.1.1.2"}),
			mustNewElement(tag.MediaStorageSOPInstanceUID, []string{"1.2.3.4.5.6.7"}),
			mustNewElement(tag.TransferSyntaxUID, []string{uid.ExplicitVRLittleEndian}),
			mustNewElement(tag.ImagePositionPatient, vals),
		}}
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			if err := Write(io.Discard, ds); err != nil {
				b.Fatal(err)
			}
		}
	})
}
