package dicom_test

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"sync"
	"testing"

	"github.com/suyashkumar/dicom"
	"github.com/suyashkumar/dicom/pkg/frame"
	"github.com/suyashkumar/dicom/pkg/tag"
	"github.com/suyashkumar/dicom/pkg/uid"
)

func mustBenchElement(b *testing.B, t tag.Tag, data any) *dicom.Element {
	b.Helper()
	elem, err := dicom.NewElement(t, data)
	if err != nil {
		b.Fatalf("dicom.NewElement(%v): %v", t, err)
	}
	return elem
}

func serializeDataset(b *testing.B, ds dicom.Dataset, opts ...dicom.WriteOption) []byte {
	b.Helper()
	var buf bytes.Buffer
	if err := dicom.Write(&buf, ds, opts...); err != nil {
		b.Fatalf("dicom.Write: %v", err)
	}
	return buf.Bytes()
}

type writeFixture struct {
	name     string
	opts     []dicom.WriteOption
	withFile bool

	once sync.Once
	ds   dicom.Dataset
	size int64
	err  error
}

func (wf *writeFixture) load(b *testing.B) (dicom.Dataset, int64) {
	b.Helper()
	wf.once.Do(func() {
		wf.ds, wf.err = dicom.ParseFile("./testdata/"+wf.name, nil)
		if wf.err != nil {
			return
		}
		var buf bytes.Buffer
		if err := dicom.Write(&buf, wf.ds, wf.opts...); err != nil {
			wf.err = err
			return
		}
		wf.size = int64(buf.Len())
	})
	if wf.err != nil {
		b.Fatalf("fixture %s setup failed: %v", wf.name, wf.err)
	}
	return wf.ds, wf.size
}

var writeFixtures = []*writeFixture{
	// 1.dcm contains a VR mismatch on (0018,1200), so SkipVRVerification
	// is required to round-trip it with dicom.Write.
	{name: "1.dcm", opts: []dicom.WriteOption{dicom.SkipVRVerification()}, withFile: true},
	// 4.dcm is ~7.5 MB; run Discard only to keep -benchtime=10x -count=7
	// fast on CI while 1.dcm/File and 5.dcm/File cover *os.File syscall paths.
	{name: "4.dcm", withFile: false},
	{name: "5.dcm", withFile: true},
}

// BenchmarkWrite benchmarks dicom.Write across real testdata files (writing to
// io.Discard and an *os.File) as well as synthetic OW and string-array
// datasets.
func BenchmarkWrite(b *testing.B) {
	for _, wf := range writeFixtures {
		b.Run(wf.name, func(b *testing.B) {
			ds, size := wf.load(b)

			b.Run("Discard", func(b *testing.B) {
				b.SetBytes(size)
				b.ResetTimer()
				for i := 0; i < b.N; i++ {
					if err := dicom.Write(io.Discard, ds, wf.opts...); err != nil {
						b.Fatalf("dicom.Write: %v", err)
					}
				}
			})

			if wf.withFile {
				b.Run("File", func(b *testing.B) {
					f, err := os.OpenFile(os.DevNull, os.O_WRONLY, 0)
					if err != nil {
						b.Fatalf("os.OpenFile(%s): %v", os.DevNull, err)
					}
					defer f.Close()

					b.SetBytes(size)
					b.ResetTimer()
					for i := 0; i < b.N; i++ {
						if err := dicom.Write(f, ds, wf.opts...); err != nil {
							b.Fatalf("dicom.Write: %v", err)
						}
					}
				})
			}
		})
	}

	b.Run("OW_1MB", func(b *testing.B) {
		owData := make([]byte, 1<<20)
		for i := range owData {
			owData[i] = byte(i)
		}
		ds := dicom.Dataset{
			Elements: []*dicom.Element{
				mustBenchElement(b, tag.TransferSyntaxUID, []string{uid.ExplicitVRLittleEndian}),
				mustBenchElement(b, tag.RedPaletteColorLookupTableData, owData),
			},
		}
		serialized := serializeDataset(b, ds)

		b.SetBytes(int64(len(serialized)))
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			if err := dicom.Write(io.Discard, ds); err != nil {
				b.Fatalf("dicom.Write: %v", err)
			}
		}
	})

	b.Run("Strings_1000", func(b *testing.B) {
		vals := make([]string, 1000)
		for i := range vals {
			vals[i] = fmt.Sprintf("%.4f", float64(i)*0.125)
		}
		ds := dicom.Dataset{
			Elements: []*dicom.Element{
				mustBenchElement(b, tag.TransferSyntaxUID, []string{uid.ExplicitVRLittleEndian}),
				mustBenchElement(b, tag.EventElapsedTimes, vals),
			},
		}
		serialized := serializeDataset(b, ds)

		b.SetBytes(int64(len(serialized)))
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			if err := dicom.Write(io.Discard, ds); err != nil {
				b.Fatalf("dicom.Write: %v", err)
			}
		}
	})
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
			mustBenchElement(b, tag.Rows, []int{rows}),
			mustBenchElement(b, tag.Columns, []int{cols}),
			mustBenchElement(b, tag.BitsAllocated, []int{bitsAllocated}),
			mustBenchElement(b, tag.NumberOfFrames, []string{"1"}),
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
			if len(info.Frames) != 1 || info.Frames[0].NativeData.BitsPerSample() != tc.bitsAllocated {
				b.Fatalf("unexpected parsed pixel data: frames=%d", len(info.Frames))
			}

			var r bytes.Reader
			b.SetBytes(int64(len(data)))
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				r.Reset(data)
				if _, err := dicom.Parse(&r, int64(len(data)), nil); err != nil {
					b.Fatalf("dicom.Parse: %v", err)
				}
			}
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

			var r bytes.Reader
			b.SetBytes(int64(len(data)))
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				r.Reset(data)
				if _, err := dicom.Parse(&r, int64(len(data)), nil); err != nil {
					b.Fatalf("dicom.Parse: %v", err)
				}
			}
		})
	}
}

func buildCharsetDatasetBytes(b *testing.B, charsetName string, numItems int) []byte {
	b.Helper()
	items := make([][]*dicom.Element, numItems)
	for i := 0; i < numItems; i++ {
		items[i] = []*dicom.Element{
			mustBenchElement(b, tag.PatientName, []string{fmt.Sprintf("DOE^JOHN^%03d", i)}),
			mustBenchElement(b, tag.PatientID, []string{fmt.Sprintf("PAT-%06d", i)}),
			mustBenchElement(b, tag.StudyDescription, []string{"CT CHEST ABDOMEN PELVIS WITH CONTRAST"}),
			mustBenchElement(b, tag.SeriesDescription, []string{"AXIAL 1.25MM SOFT TISSUE KERNEL"}),
			mustBenchElement(b, tag.InstitutionName, []string{"GENERAL HOSPITAL RADIOLOGY DEPT"}),
			mustBenchElement(b, tag.Manufacturer, []string{"ACME MEDICAL SYSTEMS"}),
			mustBenchElement(b, tag.StationName, []string{"CTSCANNER01"}),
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

		var r bytes.Reader
		b.SetBytes(int64(len(data)))
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			r.Reset(data)
			if _, err := dicom.Parse(&r, int64(len(data)), nil); err != nil {
				b.Fatalf("dicom.Parse: %v", err)
			}
		}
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
			data := buildCharsetDatasetBytes(b, tc.charsetName, 25)

			if _, err := dicom.Parse(bytes.NewReader(data), int64(len(data)), nil); err != nil {
				b.Fatalf("sanity dicom.Parse: %v", err)
			}

			var r bytes.Reader
			b.SetBytes(int64(len(data)))
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				r.Reset(data)
				if _, err := dicom.Parse(&r, int64(len(data)), nil); err != nil {
					b.Fatalf("dicom.Parse: %v", err)
				}
			}
		})
	}
}
