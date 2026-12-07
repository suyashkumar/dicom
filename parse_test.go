package dicom_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image/jpeg"
	"io"
	"os"
	"strings"
	"testing"

	"github.com/suyashkumar/dicom/pkg/tag"
	"github.com/suyashkumar/dicom/pkg/uid"

	"github.com/suyashkumar/dicom/pkg/frame"

	"github.com/suyashkumar/dicom"
)

// TestParse is an end-to-end sanity check over DICOMs in testdata/. Currently,
// it only checks that no error is returned when parsing the files.
func TestParse(t *testing.T) {
	files, err := os.ReadDir("./testdata")
	if err != nil {
		t.Fatalf("unable to read testdata/: %v", err)
	}
	for _, f := range files {
		if !f.IsDir() && strings.HasSuffix(f.Name(), ".dcm") {
			t.Run(f.Name(), func(t *testing.T) {
				dcm, err := os.Open("./testdata/" + f.Name())
				if err != nil {
					t.Errorf("Unable to open %s. Error: %v", f.Name(), err)
				}
				defer dcm.Close()
				info, err := dcm.Stat()
				if err != nil {
					t.Errorf("Unable to stat %s. Error: %v", f.Name(), err)
				}
				_, err = dicom.Parse(dcm, info.Size(), nil)
				if err != nil {
					t.Errorf("dicom.Parse(%s) unexpected error: %v", f.Name(), err)
				}
			})
		}
	}
}

func TestParseUntilEOF(t *testing.T) {
	files, err := os.ReadDir("./testdata")
	if err != nil {
		t.Fatalf("unable to read testdata/: %v", err)
	}
	for _, f := range files {
		if !f.IsDir() && strings.HasSuffix(f.Name(), ".dcm") {
			t.Run(f.Name(), func(t *testing.T) {
				dcm, err := os.Open("./testdata/" + f.Name())
				if err != nil {
					t.Errorf("Unable to open %s. Error: %v", f.Name(), err)
				}
				defer dcm.Close()

				if err != nil {
					t.Errorf("Unable to stat %s. Error: %v", f.Name(), err)
				}
				_, err = dicom.ParseUntilEOF(dcm, nil)
				if err != nil {
					t.Errorf("dicom.Parse(%s) unexpected error: %v", f.Name(), err)
				}
			})
		}
	}
}

// TestNewParserSkipMetadataReadOnNewParserInit tests that NewParser with the SkipMetadataReadOnNewParserInit option
// parses the specified dataset but not its header metadata.
func TestNewParserSkipMetadataReadOnNewParserInit(t *testing.T) {
	fStat, err := os.Stat("./testdata/1.dcm")
	if err != nil {
		t.Fatalf("Unable to stat %s. Error: %v", fStat.Name(), err)
	}

	f, err := os.Open("./testdata/1.dcm")
	if err != nil {
		t.Fatalf("Unable to open %s. Error: %v", f.Name(), err)
	}

	p, err := dicom.NewParser(f, fStat.Size(), nil, dicom.SkipMetadataReadOnNewParserInit())
	if err != nil {
		t.Fatalf("dicom.Parse(%s) unexpected error: %v", f.Name(), err)
	}

	metadata := p.GetMetadata()
	if len(metadata.Elements) > 0 {
		t.Fatalf("Found %d metadata elements despite SkipMetadataReadOnNewParserInit()", len(metadata.Elements))
	}
}

func TestParseFile_SkipPixelData(t *testing.T) {
	t.Run("WithSkipPixelData", func(t *testing.T) {
		runForEveryTestFile(t, func(t *testing.T, filename string) {
			dataset, err := dicom.ParseFile(filename, nil, dicom.SkipPixelData())
			if err != nil {
				t.Errorf("Unexpected error parsing dataset: %v, dataset: %v", err, dataset)
			}
			// If PixelData present in this DICOM, check if it's populated
			// correctly. The current test assumption is that if PixelData is
			// missing, it was not originally in the dicom (which we should
			// consider revisiting).
			el, err := dataset.FindElementByTag(tag.PixelData)
			if err == nil {
				pixelData := dicom.MustGetPixelDataInfo(el.Value)
				if !pixelData.IntentionallySkipped {
					t.Errorf("Expected pixelData.IntentionallySkipped=true, got false")
				}
				if got := len(pixelData.Frames); got != 0 {
					t.Errorf("unexpected frames length. got: %v, want: %v", got, 0)
				}
			}
		})
	})
	t.Run("WithNOSkipPixelData", func(t *testing.T) {
		runForEveryTestFile(t, func(t *testing.T, filename string) {
			dataset, err := dicom.ParseFile(filename, nil)
			if err != nil {
				t.Errorf("Unexpected error parsing dataset: %v, dataset: %v", err, dataset)
			}
			// If PixelData present in this DICOM, check if it's populated
			// correctly. The current test assumption is that if PixelData is
			// missing, it was not originally in the dicom (which we should
			// consider revisiting).
			el, err := dataset.FindElementByTag(tag.PixelData)
			if err == nil {
				pixelData := dicom.MustGetPixelDataInfo(el.Value)
				if pixelData.IntentionallySkipped {
					t.Errorf("Expected pixelData.IntentionallySkipped=false when SkipPixelData option not present, got true")
				}
				if len(pixelData.Frames) == 0 {
					t.Errorf("unexpected frames length when SkipPixelData=false. got: %v, want: >0", len(pixelData.Frames))
				}
			}
		})
	})
}

func TestParseFile_SkipProcessingPixelDataValue(t *testing.T) {
	t.Run("WithSkipProcessingPixelDataValue", func(t *testing.T) {
		runForEveryTestFile(t, func(t *testing.T, filename string) {
			dataset, err := dicom.ParseFile(filename, nil, dicom.SkipProcessingPixelDataValue())
			if err != nil {
				t.Errorf("Unexpected error parsing dataset: %v", dataset)
			}
			el, err := dataset.FindElementByTag(tag.PixelData)
			if err != nil {
				t.Errorf("Unexpected error when finding PixelData in Dataset: %v", err)
			}
			pixelData := dicom.MustGetPixelDataInfo(el.Value)
			if !pixelData.IntentionallyUnprocessed {
				t.Errorf("Expected pixelData.IntentionallyUnprocessed=true, got false")
			}
			if got := len(pixelData.Frames); got != 0 {
				t.Errorf("unexpected frames length. got: %v, want: %v", got, 0)
			}
		})
	})
	t.Run("WithNOSkipProcessingPixelDataValue", func(t *testing.T) {
		runForEveryTestFile(t, func(t *testing.T, filename string) {
			dataset, err := dicom.ParseFile(filename, nil)
			if err != nil {
				t.Errorf("Unexpected error parsing dataset: %v", dataset)
			}
			el, err := dataset.FindElementByTag(tag.PixelData)
			if err != nil {
				t.Errorf("Unexpected error when finding PixelData in Dataset: %v", err)
			}
			pixelData := dicom.MustGetPixelDataInfo(el.Value)
			if pixelData.IntentionallyUnprocessed {
				t.Errorf("Expected pixelData.IntentionallyUnprocessed=false when TestParseFile_SkipProcessingPixelDataValue option not present, got true")
			}
			if len(pixelData.Frames) == 0 {
				t.Errorf("unexpected frames length when TestParseFile_SkipProcessingPixelDataValue=false. got: %v, want: >0", len(pixelData.Frames))
			}
		})
	})
	t.Run("WithAllowErrorMetaElementGroupLength", func(t *testing.T) {
		runForEveryTestFile(t, func(t *testing.T, filename string) {
			dataset, err := dicom.ParseFile(filename, nil, dicom.AllowMissingMetaElementGroupLength())
			if err != nil {
				t.Errorf("Unexpected error parsing dataset: %v", dataset)
			}
		})
	})
}

func TestParseFile_AllowUnknownSpecificCharacterSet(t *testing.T) {
	file, err := os.CreateTemp("", "unknown_specific_character_set.dcm")
	if err != nil {
		t.Fatalf("Unexpected error when creating tempfile: %v", err)
	}

	transferSyntaxUIDElement, err := dicom.NewElement(tag.TransferSyntaxUID, []string{uid.ImplicitVRLittleEndian})
	if err != nil {
		t.Fatalf("Unexpected error when creating transfer syntax uid element: %v", err)
	}
	specificCharacterSetElement, err := dicom.NewElement(tag.SpecificCharacterSet, []string{"UNKNOWN"})
	if err != nil {
		t.Fatalf("Unexpected error when creating specific character set element: %v", err)
	}
	patientNameElement, err := dicom.NewElement(tag.PatientName, []string{"Bob", "Jones"})
	if err != nil {
		t.Fatalf("Unexpected error when creating patient name element: %v", err)
	}
	unknownCharacterSetDataset := dicom.Dataset{Elements: []*dicom.Element{
		transferSyntaxUIDElement,
		specificCharacterSetElement,
		patientNameElement,
	}}
	err = dicom.Write(file, unknownCharacterSetDataset)
	if err != nil {
		t.Errorf("Unexpected error writing dataset: %v", unknownCharacterSetDataset)
	}
	file.Close()

	t.Run("WithoutAllowUnknownSpecificCharacterSet", func(t *testing.T) {
		dataset, err := dicom.ParseFile(file.Name(), nil)
		if err == nil {
			t.Errorf("Expected error parsing dataset: %v", dataset)
		}
	})
	t.Run("WithAllowUnknownSpecificCharacterSet", func(t *testing.T) {
		dataset, err := dicom.ParseFile(file.Name(), nil, dicom.AllowUnknownSpecificCharacterSet())
		if err != nil {
			t.Errorf("Unexpected error parsing dataset: %v", dataset)
		}
	})
}

// BenchmarkParse runs sanity benchmarks over the sample files in testdata.
func BenchmarkParse(b *testing.B) {
	cases := []struct {
		name string
		opts []dicom.ParseOption
	}{
		{
			name: "NoOptions",
		},
		{
			name: "SkipPixelData",
			opts: []dicom.ParseOption{dicom.SkipPixelData()},
		},
		{
			name: "SkipProcessingPixelDataValue",
			opts: []dicom.ParseOption{dicom.SkipProcessingPixelDataValue()},
		},
	}
	for _, tc := range cases {
		b.Run(tc.name, func(b *testing.B) {
			files, err := os.ReadDir("./testdata")
			if err != nil {
				b.Fatalf("unable to read testdata/: %v", err)
			}
			for _, f := range files {
				if !f.IsDir() && strings.HasSuffix(f.Name(), ".dcm") {
					b.Run(f.Name(), func(b *testing.B) {
						dcm, err := os.Open("./testdata/" + f.Name())
						if err != nil {
							b.Errorf("Unable to open %s. Error: %v", f.Name(), err)
						}
						defer dcm.Close()

						data, err := io.ReadAll(dcm)
						if err != nil {
							b.Errorf("Unable to read file into memory for benchmark: %v", err)
						}

						b.ResetTimer()

						for i := 0; i < b.N; i++ {
							_, _ = dicom.Parse(bytes.NewBuffer(data), int64(len(data)), nil, tc.opts...)
						}
					})
				}
			}
		})
	}
}

func BenchmarkParser_NextAPI(b *testing.B) {
	files, err := os.ReadDir("./testdata")
	if err != nil {
		b.Fatalf("unable to read testdata/: %v", err)
	}
	for _, f := range files {
		if !f.IsDir() && strings.HasSuffix(f.Name(), ".dcm") {
			b.Run(f.Name(), func(b *testing.B) {
				dcm, err := os.Open("./testdata/" + f.Name())
				if err != nil {
					b.Errorf("Unable to open %s. Error: %v", f.Name(), err)
				}
				defer dcm.Close()

				data, err := io.ReadAll(dcm)
				if err != nil {
					b.Errorf("Unable to read file into memory for benchmark: %v", err)
				}

				b.ResetTimer()
				for i := 0; i < b.N; i++ {
					r := bytes.NewReader(data)
					p, _ := dicom.NewParser(r, int64(len(data)), nil)
					var err error
					for err == nil {
						_, err = p.Next()
					}
				}
			})
		}
	}
}

func mustBenchElement(b *testing.B, t tag.Tag, data any) *dicom.Element {
	b.Helper()
	elem, err := dicom.NewElement(t, data)
	if err != nil {
		b.Fatalf("dicom.NewElement(%v): %v", t, err)
	}
	return elem
}

func serializeDataset(b *testing.B, ds dicom.Dataset) []byte {
	b.Helper()
	var buf bytes.Buffer
	if err := dicom.Write(&buf, ds); err != nil {
		b.Fatalf("dicom.Write: %v", err)
	}
	return buf.Bytes()
}

func benchParseBytes(b *testing.B, data []byte) {
	b.Helper()
	var r bytes.Reader
	b.ReportAllocs()
	b.SetBytes(int64(len(data)))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		r.Reset(data)
		if _, err := dicom.Parse(&r, int64(len(data)), nil); err != nil {
			b.Fatalf("dicom.Parse: %v", err)
		}
	}
}

func buildNativePixelDatasetBytes(b *testing.B, bitsAllocated int, transferSyntaxUID string, rows, cols int) []byte {
	b.Helper()
	numPixels := rows * cols

	var pixelInfo dicom.PixelDataInfo
	switch bitsAllocated {
	case 1:
		raw := make([]byte, numPixels/8)
		for i := range raw {
			raw[i] = byte(i*31 + 0x5A)
		}
		pixelInfo = dicom.PixelDataInfo{
			IsEncapsulated:           false,
			IntentionallyUnprocessed: true,
			UnprocessedValueData:     raw,
		}
	case 8:
		nf := frame.NewNativeFrame[uint8](8, rows, cols, numPixels, 1)
		for i := range nf.RawData {
			nf.RawData[i] = uint8(i)
		}
		pixelInfo = dicom.PixelDataInfo{
			IsEncapsulated: false,
			Frames:         []*frame.Frame{{Encapsulated: false, NativeData: nf}},
		}
	case 16:
		nf := frame.NewNativeFrame[uint16](16, rows, cols, numPixels, 1)
		for i := range nf.RawData {
			nf.RawData[i] = uint16(i)
		}
		pixelInfo = dicom.PixelDataInfo{
			IsEncapsulated: false,
			Frames:         []*frame.Frame{{Encapsulated: false, NativeData: nf}},
		}
	case 32:
		nf := frame.NewNativeFrame[uint32](32, rows, cols, numPixels, 1)
		for i := range nf.RawData {
			nf.RawData[i] = uint32(i)
		}
		pixelInfo = dicom.PixelDataInfo{
			IsEncapsulated: false,
			Frames:         []*frame.Frame{{Encapsulated: false, NativeData: nf}},
		}
	default:
		b.Fatalf("unsupported bitsAllocated: %d", bitsAllocated)
	}

	ds := dicom.Dataset{
		Elements: []*dicom.Element{
			mustBenchElement(b, tag.TransferSyntaxUID, []string{transferSyntaxUID}),
			mustBenchElement(b, tag.SamplesPerPixel, []int{1}),
			mustBenchElement(b, tag.NumberOfFrames, []string{"1"}),
			mustBenchElement(b, tag.Rows, []int{rows}),
			mustBenchElement(b, tag.Columns, []int{cols}),
			mustBenchElement(b, tag.BitsAllocated, []int{bitsAllocated}),
			mustBenchElement(b, tag.PixelData, pixelInfo),
		},
	}
	return serializeDataset(b, ds)
}

// BenchmarkParseNativeBitDepths benchmarks dicom.Parse on synthetic 512x512
// native PixelData datasets across 1-bit, 8-bit, 16-bit (LE & BE), and 32-bit
// bit depths.
func BenchmarkParseNativeBitDepths(b *testing.B) {
	cases := []struct {
		name              string
		bitsAllocated     int
		transferSyntaxUID string
	}{
		{name: "1bit_512x512", bitsAllocated: 1, transferSyntaxUID: uid.ExplicitVRLittleEndian},
		{name: "8bit_512x512", bitsAllocated: 8, transferSyntaxUID: uid.ExplicitVRLittleEndian},
		{name: "16bit_LE_512x512", bitsAllocated: 16, transferSyntaxUID: uid.ExplicitVRLittleEndian},
		{name: "16bit_BE_512x512", bitsAllocated: 16, transferSyntaxUID: uid.ExplicitVRBigEndian},
		{name: "32bit_LE_512x512", bitsAllocated: 32, transferSyntaxUID: uid.ExplicitVRLittleEndian},
	}

	for _, tc := range cases {
		b.Run(tc.name, func(b *testing.B) {
			data := buildNativePixelDatasetBytes(b, tc.bitsAllocated, tc.transferSyntaxUID, 512, 512)

			// Sanity-check that the serialized dataset parses cleanly with one
			// frame of the expected bit depth.
			ds, err := dicom.Parse(bytes.NewReader(data), int64(len(data)), nil)
			if err != nil {
				b.Fatalf("sanity dicom.Parse: %v", err)
			}
			el, err := ds.FindElementByTag(tag.PixelData)
			if err != nil {
				b.Fatalf("FindElementByTag(PixelData): %v", err)
			}
			info := dicom.MustGetPixelDataInfo(el.Value)
			if len(info.Frames) != 1 || info.Frames[0].NativeData == nil {
				b.Fatalf("unexpected parsed pixel data: frames=%d", len(info.Frames))
			}
			if got := info.Frames[0].NativeData.BitsPerSample(); got != tc.bitsAllocated {
				b.Fatalf("unexpected BitsPerSample: got %d, want %d", got, tc.bitsAllocated)
			}

			benchParseBytes(b, data)
		})
	}
}

// BenchmarkParseOW benchmarks dicom.Parse on synthetic datasets containing a
// 64 KiB VR=OW element in both Little-Endian and Big-Endian transfer syntaxes.
func BenchmarkParseOW(b *testing.B) {
	cases := []struct {
		name              string
		transferSyntaxUID string
	}{
		{name: "64KiB_LE", transferSyntaxUID: uid.ExplicitVRLittleEndian},
		{name: "64KiB_BE", transferSyntaxUID: uid.ExplicitVRBigEndian},
	}

	owData := make([]byte, 64*1024)
	for i := range owData {
		owData[i] = byte(i*17 + 3)
	}

	for _, tc := range cases {
		b.Run(tc.name, func(b *testing.B) {
			ds := dicom.Dataset{
				Elements: []*dicom.Element{
					mustBenchElement(b, tag.TransferSyntaxUID, []string{tc.transferSyntaxUID}),
					mustBenchElement(b, tag.RedPaletteColorLookupTableData, owData),
				},
			}
			data := serializeDataset(b, ds)

			parsed, err := dicom.Parse(bytes.NewReader(data), int64(len(data)), nil)
			if err != nil {
				b.Fatalf("sanity dicom.Parse: %v", err)
			}
			el, err := parsed.FindElementByTag(tag.RedPaletteColorLookupTableData)
			if err != nil {
				b.Fatalf("FindElementByTag(RedPaletteColorLookupTableData): %v", err)
			}
			if got := len(dicom.MustGetBytes(el.Value)); got != len(owData) {
				b.Fatalf("unexpected OW length: got %d, want %d", got, len(owData))
			}

			benchParseBytes(b, data)
		})
	}
}

func buildCharsetDatasetBytes(b *testing.B, charsetName string, numItems int) []byte {
	b.Helper()
	items := make([][]*dicom.Element, numItems)
	for i := 0; i < numItems; i++ {
		items[i] = []*dicom.Element{
			mustBenchElement(b, tag.Manufacturer, []string{"ACME MEDICAL SYSTEMS"}),
			mustBenchElement(b, tag.InstitutionName, []string{"GENERAL HOSPITAL RADIOLOGY DEPT"}),
			mustBenchElement(b, tag.StationName, []string{"CTSCANNER01"}),
			mustBenchElement(b, tag.StudyDescription, []string{"CT CHEST ABDOMEN PELVIS WITH CONTRAST"}),
			mustBenchElement(b, tag.SeriesDescription, []string{"AXIAL 1.25MM SOFT TISSUE KERNEL"}),
			mustBenchElement(b, tag.PatientName, []string{fmt.Sprintf("DOE^JOHN^%03d", i)}),
			mustBenchElement(b, tag.PatientID, []string{fmt.Sprintf("PAT-%06d", i)}),
			mustBenchElement(b, tag.ProtocolName, []string{"ROUTINE CHEST PROTOCOL V2"}),
		}
	}

	ds := dicom.Dataset{
		Elements: []*dicom.Element{
			mustBenchElement(b, tag.TransferSyntaxUID, []string{uid.ExplicitVRLittleEndian}),
			mustBenchElement(b, tag.SpecificCharacterSet, []string{charsetName}),
			mustBenchElement(b, tag.PatientName, []string{"DOE^JANE"}),
			mustBenchElement(b, tag.RequestAttributesSequence, items),
		},
	}
	return serializeDataset(b, ds)
}

// BenchmarkParseMetadataHeavy benchmarks metadata-heavy parsing workloads:
// 1,000 FL (float32) values and ASCII string-heavy datasets using
// SpecificCharacterSet ISO_IR 192 (UTF-8) and ISO_IR 100 (Latin-1).
func BenchmarkParseMetadataHeavy(b *testing.B) {
	b.Run("FL_1000", func(b *testing.B) {
		floats := make([]float64, 1000)
		for i := range floats {
			floats[i] = float64(i)*0.25 + 1.5
		}
		ds := dicom.Dataset{
			Elements: []*dicom.Element{
				mustBenchElement(b, tag.TransferSyntaxUID, []string{uid.ExplicitVRLittleEndian}),
				mustBenchElement(b, tag.TableOfParameterValues, floats),
			},
		}
		data := serializeDataset(b, ds)

		parsed, err := dicom.Parse(bytes.NewReader(data), int64(len(data)), nil)
		if err != nil {
			b.Fatalf("sanity dicom.Parse: %v", err)
		}
		el, err := parsed.FindElementByTag(tag.TableOfParameterValues)
		if err != nil {
			b.Fatalf("FindElementByTag(TableOfParameterValues): %v", err)
		}
		if got := len(dicom.MustGetFloats(el.Value)); got != len(floats) {
			b.Fatalf("unexpected FL count: got %d, want %d", got, len(floats))
		}

		benchParseBytes(b, data)
	})

	charsetCases := []struct {
		name        string
		charsetName string
	}{
		{name: "Charset_ISO_IR_192", charsetName: "ISO_IR 192"},
		{name: "Charset_ISO_IR_100", charsetName: "ISO_IR 100"},
	}
	for _, tc := range charsetCases {
		b.Run(tc.name, func(b *testing.B) {
			const numItems = 25
			data := buildCharsetDatasetBytes(b, tc.charsetName, numItems)

			parsed, err := dicom.Parse(bytes.NewReader(data), int64(len(data)), nil)
			if err != nil {
				b.Fatalf("sanity dicom.Parse: %v", err)
			}
			el, err := parsed.FindElementByTag(tag.RequestAttributesSequence)
			if err != nil {
				b.Fatalf("FindElementByTag(RequestAttributesSequence): %v", err)
			}
			seqItems, ok := el.Value.GetValue().([]*dicom.SequenceItemValue)
			if !ok || len(seqItems) != numItems {
				b.Fatalf("unexpected RequestAttributesSequence items: ok=%v len=%d, want %d", ok, len(seqItems), numItems)
			}

			benchParseBytes(b, data)
		})
	}
}

func Example_readFile() {
	// See also: dicom.Parse, which uses a more generic io.Reader API.
	dataset, _ := dicom.ParseFile("testdata/1.dcm", nil)

	// Dataset will nicely print the DICOM dataset data out of the box.
	fmt.Println(dataset)

	// Dataset is also JSON serializable out of the box.
	j, _ := json.Marshal(dataset)
	fmt.Println(j)
}

func Example_streamingFrames() {
	frameChan := make(chan *frame.Frame)

	// Go routine to handle streaming frames as they are parsed. This may be
	// useful when parsing a large DICOM with many frames from a network source,
	// where image frames can start to be processed before the entire DICOM
	// is parsed (or even read from storage).
	go func() {
		for fr := range frameChan {
			fmt.Println(fr)
		}
	}()

	dataset, _ := dicom.ParseFile("testdata/1.dcm", frameChan)
	fmt.Println(dataset) // The full dataset
}

func Example_getImageFrames() {
	dataset, _ := dicom.ParseFile("testdata/1.dcm", nil)
	pixelDataElement, _ := dataset.FindElementByTag(tag.PixelData)
	pixelDataInfo := dicom.MustGetPixelDataInfo(pixelDataElement.Value)
	for i, fr := range pixelDataInfo.Frames {
		img, _ := fr.GetImage() // The Go image.Image for this frame
		f, _ := os.Create(fmt.Sprintf("image_%d.jpg", i))
		_ = jpeg.Encode(f, img, &jpeg.Options{Quality: 100})
		_ = f.Close()
	}
}

func runForEveryTestFile(t *testing.T, testFunc func(t *testing.T, filename string)) {
	files, err := os.ReadDir("./testdata")
	if err != nil {
		t.Fatalf("unable to read testdata/: %v", err)
	}
	for _, f := range files {
		if !f.IsDir() && strings.HasSuffix(f.Name(), ".dcm") {
			fullName := "./testdata/" + f.Name()
			t.Run(fullName, func(t *testing.T) {
				testFunc(t, fullName)
			})
		}
	}
}
