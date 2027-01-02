package dicom

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"
	"testing"

	"github.com/suyashkumar/dicom/pkg/frame"
	"github.com/suyashkumar/dicom/pkg/tag"
)

func newJSONTestElement(t *testing.T, tg tag.Tag, vr string, data any) *Element {
	t.Helper()
	v, err := NewValue(data)
	if err != nil {
		t.Fatalf("NewValue(%v) failed: %v", tg, err)
	}
	return &Element{
		Tag:                    tg,
		ValueRepresentation:    tag.GetVRKind(tg, vr),
		RawValueRepresentation: vr,
		Value:                  v,
	}
}

func tagKeyHex(tg tag.Tag) string {
	return fmt.Sprintf("%04X%04X", tg.Group, tg.Element)
}

func TestDatasetMarshalJSON_PS318KeysOrderAndVR(t *testing.T) {
	groupLengthElem := newJSONTestElement(t, tag.Tag{Group: 0x0010, Element: 0x0000}, "UL", []int{24})
	privateElem := newJSONTestElement(t, tag.Tag{Group: 0x001B, Element: 0x1001}, "LO", []string{"custom"})
	ds := &Dataset{
		Elements: []*Element{
			newJSONTestElement(t, tag.Rows, "US", []int{64, 128}),
			groupLengthElem,
			newJSONTestElement(t, tag.PatientName, "PN", []string{"Doe^John"}),
			newJSONTestElement(t, tag.SOPClassUID, "UI", []string{"1.2.840.10008.5.1.4.1.1.7"}),
			privateElem,
		},
	}

	b, err := json.Marshal(ds)
	if err != nil {
		t.Fatalf("json.Marshal(dataset) unexpected error: %v", err)
	}
	s := string(b)

	for _, lookFor := range []string{
		`"00080016":{"vr":"UI","Value":["1.2.840.10008.5.1.4.1.1.7"]}`,
		`"00100010":{"vr":"PN","Value":[{"Alphabetic":"Doe^John"}]}`,
		`"00280010":{"vr":"US","Value":[64,128]}`,
		`"001B1001":{"vr":"LO","Value":["custom"]}`,
	} {
		if !strings.Contains(s, lookFor) {
			t.Errorf("expected JSON to contain %s, got: %s", lookFor, s)
		}
	}
	if strings.Contains(s, `"00100000"`) {
		t.Errorf("Group Length attribute 00100000 must not be included: %s", s)
	}
	if strings.Contains(s, `"Group"`) || strings.Contains(s, `"valueLength"`) || strings.Contains(s, `"elements"`) {
		t.Errorf("legacy Go struct wrapper keys leaked into DICOM JSON: %s", s)
	}

	i1 := strings.Index(s, `"00080016"`)
	i2 := strings.Index(s, `"00100010"`)
	i3 := strings.Index(s, `"001B1001"`)
	i4 := strings.Index(s, `"00280010"`)
	if !(i1 >= 0 && i1 < i2 && i2 < i3 && i3 < i4) {
		t.Errorf("top level tag keys not in ascending lexicographic order: %s", s)
	}
}

func TestDatasetMarshalJSON_EmptyAndNullStringSemantics(t *testing.T) {
	loElem := newJSONTestElement(t, tag.InstitutionName, "LO", []string{""})
	csElem := newJSONTestElement(t, tag.ImageType, "CS", []string{"ORIGINAL", "", "PRIMARY"})
	dsElem := newJSONTestElement(t, tag.SliceThickness, "DS", []string{"1.234567890123456789", ""})
	isElem := newJSONTestElement(t, tag.SeriesNumber, "IS", []string{"12", "-4"})
	ds := &Dataset{Elements: []*Element{loElem, csElem, dsElem, isElem}}

	b, err := json.Marshal(ds)
	if err != nil {
		t.Fatalf("json.Marshal err: %v", err)
	}
	var decoded map[string]map[string]json.RawMessage
	if err := json.Unmarshal(b, &decoded); err != nil {
		t.Fatalf("not a JSON object of attribute objects: %v", err)
	}

	emptyTagKey := tagKeyHex(loElem.Tag)
	rawEmpty, ok := decoded[emptyTagKey]
	if !ok {
		t.Fatalf("empty LO tag %s missing from dataset JSON: %s", emptyTagKey, b)
	}
	if len(rawEmpty) != 1 || string(rawEmpty["vr"]) != `"LO"` {
		t.Errorf("empty attribute must contain only vr per F.2.5, got: %s", rawEmpty)
	}

	s := string(b)
	for _, want := range []string{
		`"Value":["ORIGINAL",null,"PRIMARY"]`,
		`"Value":["1.234567890123456789",null]`,
		`"Value":["12","-4"]`,
	} {
		if !strings.Contains(s, want) {
			t.Errorf("expected %s in JSON: %s", want, s)
		}
	}
}

func TestElementMarshalJSONBinaryInline(t *testing.T) {
	cases := []struct {
		name   string
		tag    tag.Tag
		vr     string
		data   []byte
		expect string
	}{
		{name: "OB base64", tag: tag.Tag{Group: 0x7FE0, Element: 0x0008}, vr: "OB", data: []byte{0, 1, 2, 3, 252}, expect: `{"vr":"OB","InlineBinary":"AAECA/w="}`},
		{name: "OW base64", tag: tag.Tag{Group: 0x0018, Element: 0x1234}, vr: "OW", data: []byte{1, 2, 3, 4}, expect: `{"vr":"OW","InlineBinary":"AQIDBA=="}`},
		{name: "UN base64", tag: tag.Tag{Group: 0x0011, Element: 0x1234}, vr: "UN", data: []byte{0, 1, 2}, expect: `{"vr":"UN","InlineBinary":"AAEC"}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			el := newJSONTestElement(t, tc.tag, tc.vr, tc.data)
			b, err := json.Marshal(el)
			if err != nil {
				t.Fatalf("marshal error: %v", err)
			}
			if string(b) != tc.expect {
				t.Errorf("got %s, want %s", string(b), tc.expect)
			}
		})
	}

	emptyOB := newJSONTestElement(t, tag.Tag{Group: 0x7FE0, Element: 0x0008}, "OB", []byte{})
	b, err := json.Marshal(emptyOB)
	if err != nil || string(b) != `{"vr":"OB"}` {
		t.Errorf("empty OB should emit vr only, got %s err=%v", string(b), err)
	}

	// Mismatch byte type for a binary VR must fail visibly rather than silently coerce strings.
	mismatch := newJSONTestElement(t, tag.Tag{Group: 0x7FE0, Element: 0x0008}, "OB", []string{"not bytes"})
	if _, err := json.Marshal(mismatch); err == nil {
		t.Errorf("expected error marshaling strings with OB binary VR")
	}
	// UN with sequence item structures cannot be losslessly represented as raw octet stream InlineBinary.
	unSeq := newJSONTestElement(t, tag.Tag{Group: 0x0045, Element: 0x1010}, "UN", [][]*Element{
		{newJSONTestElement(t, tag.PatientName, "PN", []string{"Bob"})},
		{}, // Empty item in sequence must become {} object per F.2.5 even on UN-typed SQ-loaded data.
	})
	b, err = json.Marshal(unSeq)
	if err != nil {
		t.Errorf("UN value with sequence items must serialize as SQ array without error, got err=%v", err)
	} else if string(b) != `{"vr":"SQ","Value":[{"00100010":{"vr":"PN","Value":[{"Alphabetic":"Bob"}]}},{}]}` {
		t.Errorf("unexpected UN sequence JSON: got %s", string(b))
	}
}

func TestElementMarshalJSONAttributeTagVR(t *testing.T) {
	at := newJSONTestElement(t, tag.FrameIncrementPointer, "AT", []int{0x0010, 0x0010, 0x0020, 0x0013})
	b, err := json.Marshal(at)
	if err != nil || string(b) != `{"vr":"AT","Value":["00100010","00200013"]}` {
		t.Errorf("AT result mismatch: got %s err=%v", string(b), err)
	}

	emptyAT := newJSONTestElement(t, tag.FrameIncrementPointer, "AT", []int{})
	b, err = json.Marshal(emptyAT)
	if err != nil || string(b) != `{"vr":"AT"}` {
		t.Errorf("empty AT result mismatch: got %s err=%v", string(b), err)
	}

	oddAT := newJSONTestElement(t, tag.FrameIncrementPointer, "AT", []int{0x0010, 0x0010, 0x0020})
	if _, err := json.Marshal(oddAT); err == nil {
		t.Errorf("expected error on odd-length AT integer list")
	}
	overflowAT := newJSONTestElement(t, tag.FrameIncrementPointer, "AT", []int{70000, 1})
	if _, err := json.Marshal(overflowAT); err == nil {
		t.Errorf("expected error on AT word > uint16")
	}
}

func TestElementMarshalJSONPersonNameVR(t *testing.T) {
	cases := []struct {
		name   string
		vals   []string
		expect string
	}{
		{name: "single group", vals: []string{"Doe^John"}, expect: `{"vr":"PN","Value":[{"Alphabetic":"Doe^John"}]}`},
		{
			name:   "all three groups and phonetic",
			vals:   []string{"Doe^John=山田^太郎=ﾔﾏﾀﾞ"},
			expect: `{"vr":"PN","Value":[{"Alphabetic":"Doe^John","Ideographic":"山田^太郎","Phonetic":"ﾔﾏﾀﾞ"}]}`,
		},
		{
			name:   "omit empty middle group",
			vals:   []string{"Doe^John==ﾔﾏﾀﾞ"},
			expect: `{"vr":"PN","Value":[{"Alphabetic":"Doe^John","Phonetic":"ﾔﾏﾀﾞ"}]}`,
		},
		{
			name:   "empty alpha kept id-eo",
			vals:   []string{"=山田太郎"},
			expect: `{"vr":"PN","Value":[{"Ideographic":"山田太郎"}]}`,
		},
		{name: "empty list strings", vals: []string{""}, expect: `{"vr":"PN"}`},
		{
			name:   "multi value with empty PN element -> null",
			vals:   []string{"Doe^John", "", "Chen^Li"},
			expect: `{"vr":"PN","Value":[{"Alphabetic":"Doe^John"},null,{"Alphabetic":"Chen^Li"}]}`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			el := newJSONTestElement(t, tag.PatientName, "PN", tc.vals)
			b, err := json.Marshal(el)
			if err != nil {
				t.Fatalf("PN marshal err: %v", err)
			}
			if string(b) != tc.expect {
				t.Errorf("got %s\nwant %s", string(b), tc.expect)
			}
		})
	}

	tooManyGroups := newJSONTestElement(t, tag.PatientName, "PN", []string{"a=b=c=d"})
	if _, err := json.Marshal(tooManyGroups); err == nil {
		t.Errorf("expected error on invalid PN with 4 component groups")
	}
}

func TestElementMarshalJSONNumericAndPixelDataVRs(t *testing.T) {
	fl := newJSONTestElement(t, tag.Tag{Group: 0x0018, Element: 0x0050}, "FL", []float64{1.5, -2.25})
	b, err := json.Marshal(fl)
	if err != nil || string(b) != `{"vr":"FL","Value":[1.5,-2.25]}` {
		t.Errorf("FL expected numbers: got %s err=%v", string(b), err)
	}

	emptyInts := newJSONTestElement(t, tag.Tag{Group: 0x0018, Element: 0x1050}, "SL", []int{})
	b, err = json.Marshal(emptyInts)
	if err != nil || string(b) != `{"vr":"SL"}` {
		t.Errorf("empty numeric VR expected only vr: got %s err=%v", string(b), err)
	}

	// DS is allowed by Table F.2.3-1 as either Number or String; explicit int values still serialize as numbers.
	intDS := newJSONTestElement(t, tag.SliceThickness, "DS", []int{3, 4})
	b, err = json.Marshal(intDS)
	if err != nil || string(b) != `{"vr":"DS","Value":[3,4]}` {
		t.Errorf("int DS numbers: got %s err=%v", string(b), err)
	}

	// NaN is not a valid JSON number per PS3.18 F.2.3 mapping (Number), so return encoding error.
	nanFloat := newJSONTestElement(t, tag.Tag{Group: 0x0018, Element: 0x0050}, "FL", []float64{math.NaN()})
	if _, err := json.Marshal(nanFloat); err == nil {
		t.Errorf("expected error for NaN float in JSON number VR")
	}

	// Unprocessed pixel data encodes its original unmodified DICOM Value Field bytes as InlineBinary.
	unprocessed := newJSONTestElement(t, tag.PixelData, "OW", PixelDataInfo{IntentionallyUnprocessed: true, UnprocessedValueData: []byte{0xAA, 0xBB}})
	b, err = json.Marshal(unprocessed)
	if err != nil || string(b) != `{"vr":"OW","InlineBinary":"qrs="}` {
		t.Errorf("unprocessed pixeldata mismatch: %s err=%v", string(b), err)
	}

	// Native frames serialize raw sample slices to little-endian pixel byte stream.
	nf := frame.NewNativeFrame[uint8](8, 1, 2, 2, 2)
	copy(nf.RawData, []byte{10, 20, 30, 40})
	nativePx := newJSONTestElement(t, tag.PixelData, "OW", PixelDataInfo{Frames: []*frame.Frame{{NativeData: nf}}})
	b, err = json.Marshal(nativePx)
	if err != nil || string(b) != `{"vr":"OW","InlineBinary":"ChQeKA=="}` {
		t.Errorf("native pixeldata mismatch: %s err=%v", string(b), err)
	}

	// Encapsulated frames inline base64 their frame bytes without silently dropping data.
	encFrames := []*frame.Frame{{Encapsulated: true, EncapsulatedData: frame.EncapsulatedFrame{Data: []byte{0x10, 0x20}}}}
	encPx := newJSONTestElement(t, tag.PixelData, "OB", PixelDataInfo{IsEncapsulated: true, Frames: encFrames})
	b, err = json.Marshal(encPx)
	if err != nil {
		t.Fatalf("encapsulated pixel marshal err: %v", err)
	}
	var encObj map[string]string
	if err := json.Unmarshal(b, &encObj); err != nil {
		t.Fatal(err)
	}
	decodedEnc, decErr := base64.StdEncoding.DecodeString(encObj["InlineBinary"])
	if decErr != nil || string(decodedEnc) != string([]byte{0x10, 0x20}) || encObj["vr"] != "OB" {
		t.Errorf("encapsulated pixel inline binary mismatch: %s", string(b))
	}

	refPx := newJSONTestElement(t, tag.PixelData, "OW", PixelDataInfo{IntentionallySkipped: true})
	b, err = json.Marshal(refPx)
	if err != nil || string(b) != `{"vr":"OW"}` {
		t.Errorf("skipped pixeldata expected vr only: got %s err=%v", string(b), err)
	}

	badNilFrame := newJSONTestElement(t, tag.PixelData, "OW", PixelDataInfo{Frames: []*frame.Frame{nil}})
	if _, err := json.Marshal(badNilFrame); err == nil {
		t.Errorf("expected error for nil pixel data frame pointer")
	}
	// Frame marked encapsulated inside Info.IsEncapsulated false still follows its own frame flag cleanly:
	mixedSource := newJSONTestElement(t, tag.PixelData, "OW", PixelDataInfo{Frames: []*frame.Frame{{Encapsulated: true, EncapsulatedData: frame.EncapsulatedFrame{Data: []byte{1, 2}}}}})
	b, err = json.Marshal(mixedSource)
	if err != nil {
		t.Errorf("mixed frame flag marshal unexpectedly failed: %v", err)
	}
}

func TestDICOMJSONSequencesDatasetsAndErrors(t *testing.T) {
	innerSq := newJSONTestElement(
		t,
		tag.Tag{Group: 0x0040, Element: 0xA730},
		"SQ",
		[][]*Element{
			{
				newJSONTestElement(t, tag.Rows, "US", []int{5}),
				newJSONTestElement(t, tag.PatientName, "PN", []string{"Bob"}),
			},
			{}, // Empty item -> must become {} per F.2.5
		},
	)
	b, err := json.Marshal(innerSq)
	if err != nil {
		t.Fatalf("sequence json.Marshal err: %v", err)
	}
	wantPrefix := `{"vr":"SQ","Value":[{"00100010":`
	s := string(b)
	if !strings.HasPrefix(s, wantPrefix) {
		t.Fatalf("sequence item keys not sorted lexicographically or wrong payload: got %s", s)
	}
	// Empty trailing item should end as {}, not null or [] :
	if !strings.HasSuffix(s, `,{}]}`) {
		t.Errorf("expected final empty sequence item as {}, got: %s", s)
	}
	// Decode and check counts/types robustly.
	var root map[string]any
	if err := json.Unmarshal(b, &root); err != nil {
		t.Fatalf("SQ JSON invalid: %v", err)
	}
	seqVals, ok := root["Value"].([]any)
	if !ok || len(seqVals) != 2 {
		t.Fatalf("expected SQ Value array of 2 items, got %v", root["Value"])
	}
	emptyItem, ok := seqVals[1].(map[string]any)
	if !ok || len(emptyItem) != 0 {
		t.Errorf("expected second SQ item to be empty object {}, got %v", seqVals[1])
	}

	// Empty sequence zero items -> no Value per F.2.5.
	emptySeq := newJSONTestElement(t, tag.Tag{Group: 0x0040, Element: 0xA730}, "SQ", [][]*Element{})
	b, err = json.Marshal(emptySeq)
	if err != nil || string(b) != `{"vr":"SQ"}` {
		t.Errorf("empty SQ expected only vr, got %s err=%v", string(b), err)
	}

	// Nested sequence item must also omit Group Length attributes.
	seqWithGL := newJSONTestElement(t, tag.Tag{Group: 0x0040, Element: 0xA730}, "SQ", [][]*Element{{
		newJSONTestElement(t, tag.Tag{Group: 0x0010, Element: 0x0000}, "UL", []int{10}),
	}})
	b, err = json.Marshal(seqWithGL)
	if err != nil {
		t.Errorf("seqWithGL err: %v", err)
	}
	if strings.Contains(string(b), `"00100000"`) {
		t.Errorf("sequence item emitted group length 00100000: %s", string(b))
	}

	// Wrong Value Type on SQ errors cleanly.
	badSq := newJSONTestElement(t, tag.Tag{Group: 0x0040, Element: 0xA730}, "SQ", []int{1, 2})
	if _, err := json.Marshal(badSq); err == nil {
		t.Errorf("expected type mismatch error on SQ with ints slice")
	}
}

func TestDatasetMarshalJSON_NilDuplicateAndVrFallbacksAndOrdering(t *testing.T) {
	var nilDS *Dataset
	b, err := json.Marshal(nilDS)
	if err != nil || string(b) != "null" {
		t.Errorf("json.Marshal(nil Dataset) got %s err=%v", string(b), err)
	}

	emptyDS, err := json.Marshal(&Dataset{Elements: nil})
	if err != nil || string(emptyDS) != `{}` {
		t.Errorf("empty Dataset expected {}, got %s err=%v", string(emptyDS), err)
	}

	pn := newJSONTestElement(t, tag.PatientName, "PN", []string{"Doe^Jane"})
	dupDS := &Dataset{Elements: []*Element{pn, newJSONTestElement(t, tag.PatientName, "PN", []string{"Other"})}}
	if _, err := json.Marshal(dupDS); err == nil {
		t.Errorf("expected duplicate tag error")
	}

	nilElemDS := &Dataset{Elements: []*Element{nil}}
	if _, err := json.Marshal(nilElemDS); err == nil {
		t.Errorf("expected nil element error in Dataset")
	}

	// Empty RawValueRepresentation falls back to tag dictionary VR for known tags.
	fallback := &Element{
		Tag:                    tag.PatientName,
		ValueRepresentation:    tag.VRStringList,
		RawValueRepresentation: "",
		Value:                  mustNewValue([]string{"Fallback^Name"}),
	}
	b, err = json.Marshal(fallback)
	if err != nil {
		t.Fatalf("fallback marshal err: %v", err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(b, &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded["vr"] != "PN" {
		t.Errorf("expected dictionary fallback vr PN on known tag, got %v", decoded["vr"])
	}

	// Raw VR missing on unknown/private tag falls back to VRKind canonical code:
	privBG := tag.Tag{Group: 0x0031, Element: 0x0010}
	privateTag := privBG
	cases := []struct {
		kind   tag.VRKind
		wantVR string
		data   any
	}{
		{tag.VRStringList, "LO", []string{"hello"}},
		{tag.VRBytes, "OB", []byte{1, 2, 3}},
		{tag.VRString, "LT", []string{"text"}},
		{tag.VRUInt16List, "US", []int{5}},
		{tag.VRUInt32List, "UL", []int{15}},
		{tag.VRInt16List, "SS", []int{-3}},
		{tag.VRInt32List, "SL", []int{-25}},
		{tag.VRFloat32List, "FL", []float64{1.25}},
		{tag.VRFloat64List, "FD", []float64{2.75}},
		{tag.VRSequence, "SQ", [][]*Element{{}}},
		{tag.VRItem, "SQ", [][]*Element{{}}},
		{tag.VRTagList, "AT", []int{0x0010, 0x0010}},
		{tag.VRDate, "DA", []string{"20260101"}},
		{tag.VRPixelData, "OW", PixelDataInfo{IntentionallySkipped: true}},
		{tag.VRUnknown, "UN", []byte{0xFF}},
		{tag.VRKind(999), "UN", []byte{0x01}},
	}
	for _, tc := range cases {
		el := &Element{
			Tag:                    privateTag,
			ValueRepresentation:    tc.kind,
			RawValueRepresentation: "",
			Value:                  mustNewValue(tc.data),
		}
		b, err := json.Marshal(el)
		if err != nil {
			t.Errorf("fallback kind %v marshal err: %v", tc.kind, err)
			continue
		}
		var obj map[string]any
		if err := json.Unmarshal(b, &obj); err != nil {
			t.Fatalf("invalid fallback JSON %s: %v", string(b), err)
		}
		if obj["vr"] != tc.wantVR {
			t.Errorf("kind %v expected fallback vr %q, got JSON %s", tc.kind, tc.wantVR, string(b))
		}
	}
}

func TestElementMarshalJSONNilAndTypeMismatch(t *testing.T) {
	var nilElem *Element
	b, err := json.Marshal(nilElem)
	if err != nil || string(b) != "null" {
		t.Errorf("json.Marshal(nil Element) got %s err=%v", string(b), err)
	}
	// Valid simple standalone element returns vr+Value object not legacy tag wrapper.
	el := newJSONTestElement(t, tag.PatientName, "PN", []string{"Jane^Test"})
	b, err = json.Marshal(el)
	if err != nil || string(b) != `{"vr":"PN","Value":[{"Alphabetic":"Jane^Test"}]}` {
		t.Errorf("standalone Element JSON mismatch: %s err=%v", string(b), err)
	}
	// Mismatched string slice on numeric VR errors explicitly.
	mismatchedNum := newJSONTestElement(t, tag.Rows, "US", []string{"not-a-number"})
	if _, err := json.Marshal(mismatchedNum); err == nil {
		t.Errorf("expected mismatch type error on US with strings")
	}

	nilValueElem := &Element{Tag: tag.PatientName, RawValueRepresentation: "PN"}
	if _, err := json.Marshal(nilValueElem); err == nil {
		t.Errorf("expected error on nil element Value")
	}

	// Default string VR with non-string value errors cleanly:
	badStr := newJSONTestElement(t, tag.InstitutionName, "LO", []int{1})
	if _, err := json.Marshal(badStr); err == nil {
		t.Errorf("expected error for string VR with int slice value")
	}
	// Number-or-string VR (DS) given invalid structurally type errors cleanly:
	badDS := newJSONTestElement(t, tag.SliceThickness, "DS", PixelDataInfo{})
	if _, err := json.Marshal(badDS); err == nil {
		t.Errorf("expected error marshaling DS with pixelData value")
	}
	// Binary VR with sequence value errors cleanly:
	badBinSeq := newJSONTestElement(t, tag.Tag{Group: 0x0018, Element: 0x1234}, "OW", [][]*Element{{}})
	if _, err := json.Marshal(badBinSeq); err == nil {
		t.Errorf("expected error for OW with sequence value")
	}
}

func TestParsedDICOMFileProducesStructuredDICOMJSON(t *testing.T) {
	ds, err := ParseFile("testdata/3.dcm", nil)
	if err != nil {
		t.Fatalf("ParseFile testdata/3.dcm err: %v", err)
	}
	b, err := json.Marshal(&ds)
	if err != nil {
		t.Fatalf("json.Marshal on parsed dataset err: %v", err)
	}
	var obj map[string]map[string]any
	if err := json.Unmarshal(b, &obj); err != nil {
		t.Fatalf("expected top-level JSON object map of tags: %v (got prefix %s)", err, string(b[:60]))
	}
	if len(obj) < 100 {
		t.Fatalf("expected >100 non-meta tags in testdata/3.dcm, got %d", len(obj))
	}

	foundSeq, foundPN, foundOBorOW := false, false, false
	innerPartsChecked := 0
	for key, attr := range obj {
		if len(key) != 8 || strings.ToUpper(key) != key {
			t.Fatalf("invalid tag key %q (must be 8 uppercase hex chars)", key)
		}
		if _, perr := strconv.ParseUint(key, 16, 32); perr != nil {
			t.Fatalf("tag key %q non-hex: %v", key, perr)
		}
		if strings.HasSuffix(key, "0000") {
			t.Fatalf("Group Length %s must be excluded", key)
		}
		vrVal, ok := attr["vr"].(string)
		if !ok || len(vrVal) != 2 {
			t.Fatalf("attribute %s invalid or missing string vr: %v", key, attr["vr"])
		}
		_, hasVal := attr["Value"]
		_, hasInline := attr["InlineBinary"]
		_, hasBulk := attr["BulkDataURI"]
		if (hasVal && hasInline) || hasBulk {
			t.Fatalf("attribute %s contains conflicting value representations: %v", key, attr)
		}
		switch vrVal {
		case "SQ":
			foundSeq = true
			if !hasVal {
				break // Empty sequence omits Value per PS3.18 F.2.5.
			}
			items, ok := attr["Value"].([]any)
			if !ok {
				t.Fatalf("SQ attribute %s Value must be array, got %T", key, attr["Value"])
			}
			for _, it := range items {
				m, ok := it.(map[string]any)
				if !ok {
					t.Fatalf("SQ item for %s is not a JSON object: %T", key, it)
				}
				innerPartsChecked += len(m)
			}
		case "PN":
			if !hasVal {
				break
			}
			foundPN = true
			arr, ok := attr["Value"].([]any)
			if !ok {
				t.Fatalf("PN Value not []any for %s", key)
			}
			for _, nv := range arr {
				if nv == nil {
					continue
				}
				pnObj, ok := nv.(map[string]any)
				if !ok {
					t.Fatalf("PN value for %s not an object: %T", key, nv)
				}
				for pnKey := range pnObj {
					if pnKey != "Alphabetic" && pnKey != "Ideographic" && pnKey != "Phonetic" {
						t.Fatalf("unexpected PN group member %q in %s", pnKey, key)
					}
				}
			}
		case "OB", "OW", "UN":
			foundOBorOW = true
			if hasInline {
				s, ok := attr["InlineBinary"].(string)
				if !ok || len(s)%4 != 0 {
					t.Fatalf("InlineBinary for %s must be base64 string", key)
				}
			}
		}
	}
	if !foundSeq || !foundPN || !foundOBorOW || innerPartsChecked == 0 {
		t.Errorf("expected 3.dcm to exercise SQ, PN and OB/OW JSON forms (seq=%v pn=%v bin=%v inner=%d)", foundSeq, foundPN, foundOBorOW, innerPartsChecked)
	}
}

type nonNumericRawFrame struct {
	frame.INativeFrame
}

func (nonNumericRawFrame) RawDataSlice() any { return []string{"not numeric binary data"} }

func TestDICOMJSONRemainingErrorGuardsAndDSFloatBranch(t *testing.T) {
	// DS float slice values map to JSON numbers (DS Table F.2.3-1 allows Number or String).
	dsFloat := newJSONTestElement(t, tag.SliceThickness, "DS", []float64{2.5, 3.25})
	b, err := json.Marshal(dsFloat)
	if err != nil || string(b) != `{"vr":"DS","Value":[2.5,3.25]}` {
		t.Errorf("DS float64 value mismatch: got %s err=%v", string(b), err)
	}

	// Dataset wrapper propagates inner attribute error in DICOM JSON map context.
	badInsideDataset := &Element{Tag: tag.PatientName, RawValueRepresentation: "LO", Value: nil}
	if _, err := json.Marshal(&Dataset{Elements: []*Element{badInsideDataset}}); err == nil {
		t.Errorf("expected dataset-level tag wrapped error")
	}

	// Sequence index error wrapper propagates item map errors with sequence item position.
	nestedBadItem := newJSONTestElement(t, tag.LanguageCodeSequence, "SQ", [][]*Element{
		{newJSONTestElement(t, tag.PatientName, "PN", []string{"A"})},
		{
			newJSONTestElement(t, tag.PatientName, "PN", []string{"Dup1"}),
			newJSONTestElement(t, tag.PatientName, "PN", []string{"Dup2"}),
		},
	})
	if _, err := json.Marshal(nestedBadItem); err == nil {
		t.Errorf("expected nested sequence item duplicate tag error")
	} else if !strings.Contains(err.Error(), "sequence item 1") || !strings.Contains(err.Error(), "duplicate tag") {
		t.Errorf("expected sequence item 1 duplicate tag error message, got: %v", err)
	}

	// AT non-int input errors:
	atWrongType := newJSONTestElement(t, tag.FrameIncrementPointer, "AT", []string{"00100010"})
	if _, err := json.Marshal(atWrongType); err == nil {
		t.Errorf("expected AT string value type error")
	}
	// PN non-string input errors:
	pnWrongType := newJSONTestElement(t, tag.PatientName, "PN", []int{1, 2})
	if _, err := json.Marshal(pnWrongType); err == nil {
		t.Errorf("expected PN int value type error")
	}

	// Mixture coverage with binaryNative nil guard and binary.Write encode failure branch:
	pixNilNative := newJSONTestElement(t, tag.PixelData, "OW", PixelDataInfo{Frames: []*frame.Frame{{Encapsulated: false, NativeData: nil}}})
	if _, err := json.Marshal(pixNilNative); err == nil {
		t.Errorf("expected nil native data error")
	}
	pixBadRawSlice := newJSONTestElement(t, tag.PixelData, "OW", PixelDataInfo{Frames: []*frame.Frame{{Encapsulated: false, NativeData: nonNumericRawFrame{}}}})
	if _, err := json.Marshal(pixBadRawSlice); err == nil {
		t.Errorf("expected binary.Write encoding failure on non-fixed binary slice")
	}
}

func jsonMarshalRecoverTest(v any) (b []byte, err error, didPanic bool) {
	defer func() {
		if r := recover(); r != nil {
			didPanic = true
		}
	}()
	b, err = json.Marshal(v)
	return
}

func TestJSONMarshalValueReceiversValuePointerAndParsedData(t *testing.T) {
	// 1) Exact README / Parse API usage: ParseFile returns Dataset BY VALUE and user marshals by value.
	ds, err := ParseFile("testdata/6.dcm", nil)
	if err != nil {
		t.Fatalf("ParseFile(testdata/6.dcm) err: %v", err)
	}
	bByValue, errVal := json.Marshal(ds)
	bByPtr, errPtr := json.Marshal(&ds)
	if errVal != nil || errPtr != nil {
		t.Fatalf("Marshal errors value=%v ptr=%v", errVal, errPtr)
	}
	if string(bByValue) != string(bByPtr) {
		t.Fatalf("value marshal differs from pointer marshal:\nvalue: %s\nptr: %s", bByValue[:120], bByPtr[:120])
	}
	var root map[string]map[string]json.RawMessage
	if err := json.Unmarshal(bByValue, &root); err != nil {
		t.Fatalf("value-marshaled Dataset is not tag-keyed JSON object: %v (prefix=%.60s)", err, string(bByValue))
	}
	if _, legacyWrap := root["elements"]; legacyWrap || len(root) < 20 {
		t.Fatalf("expected DICOM tag-keyed object with data elements, got keys sample=%v, count=%d", bByValue[:60], len(root))
	}
	for k := range root {
		if len(k) != 8 {
			t.Fatalf("invalid non 8-hex tag key %q in value-marshaled dataset", k)
		}
	}

	// Standalone value Element vs pointer Element must produce identical conforming attribute objects:
	valElem := *ds.Elements[5]
	bElemVal, err := json.Marshal(valElem)
	if err != nil {
		t.Fatal(err)
	}
	bElemPtr, err2 := json.Marshal(&valElem)
	if err != nil || err2 != nil || string(bElemVal) != string(bElemPtr) {
		t.Errorf("Element value vs pointer mismatch: %s vs %s (errs %v, %v)", string(bElemVal), string(bElemPtr), err, err2)
	}
	if strings.Contains(string(bElemVal), `"tag"`) || strings.Contains(string(bElemVal), `"rawVR"`) {
		t.Errorf("value-marshaled Element leaked legacy struct tags: %s", string(bElemVal))
	}

	// Nil pointers passed to encoding/json must safely encode to JSON null:
	if bNil, err := json.Marshal((*Dataset)(nil)); err != nil || string(bNil) != "null" {
		t.Errorf("nil *Dataset json.Marshal got %q err=%v", string(bNil), err)
	}
	if bNil, err := json.Marshal((*Element)(nil)); err != nil || string(bNil) != "null" {
		t.Errorf("nil *Element json.Marshal got %q err=%v", string(bNil), err)
	}
}

func TestPixelDataOneBitNativeFrames(t *testing.T) {
	// 8 samples matching 10110010 (0xB2) under Bit7..Bit0 assignment in library's bit unpack loop:
	nf8 := frame.NewNativeFrame[int](1, 1, 1, 8, 1)
	copy(nf8.RawData, []int{1, 0, 1, 1, 0, 0, 1, 0})
	p8 := newJSONTestElement(t, tag.PixelData, "OW", PixelDataInfo{Frames: []*frame.Frame{{NativeData: nf8}}})
	b, err := json.Marshal(p8)
	if err != nil {
		t.Fatalf("1-bit 8-sample PixelData should marshal without error, got %v", err)
	} else if string(b) != `{"vr":"OW","InlineBinary":"sg=="}` {
		t.Errorf("wrong 8-sample packed bytes: got %s, want base64 sg== (0xB2)", string(b))
	}

	// 10 samples (non-multiple-of-8 trailing partial byte with zero bits high/unused remainder zero):
	nf10 := frame.NewNativeFrame[int](1, 1, 1, 10, 1)
	copy(nf10.RawData, []int{1, 1, 1, 0, 0, 1, 1, 0, 1, 0})
	p10 := newJSONTestElement(t, tag.PixelData, "OW", PixelDataInfo{Frames: []*frame.Frame{{NativeData: nf10}}})
	b, err = json.Marshal(p10)
	if err != nil {
		t.Fatalf("partial-byte 1-bit PixelData should marshal without error, got %v", err)
	} else if string(b) != `{"vr":"OW","InlineBinary":"5oA="}` {
		t.Errorf("wrong packed bytes for partial 1-bit tail: got %s, want base64 5oA= (0xE6,0x80)", string(b))
	}

	// Zero-bit / empty 1-bit frames intentionally empty -> only vr (no InlineBinary), matching F.2.5.
	nf0 := frame.NewNativeFrame[int](1, 0, 0, 0, 1)
	p0 := newJSONTestElement(t, tag.PixelData, "OW", PixelDataInfo{Frames: []*frame.Frame{{NativeData: nf0}}})
	b, err = json.Marshal(p0)
	if err != nil || string(b) != `{"vr":"OW"}` {
		t.Errorf("empty 1-bit frame output %s err=%v", string(b), err)
	}

	// PixelData held under an alternate VR such as UN must not fall through plain []byte assertion.
	pixAltVR := newJSONTestElement(t, tag.PixelData, "UN", PixelDataInfo{UnprocessedValueData: []byte{0xAA, 0xBB}})
	b, err = json.Marshal(pixAltVR)
	if err != nil || string(b) != `{"vr":"UN","InlineBinary":"qrs="}` {
		t.Errorf("UN-typed pixelData value expected base64 inline: got %s err=%v", string(b), err)
	}
}

func TestDICOMJSONNilSequenceItemHandledWithoutPanic(t *testing.T) {
	badVal := &sequencesValue{value: []*SequenceItemValue{nil}}
	badElem := &Element{
		Tag:                    tag.LanguageCodeSequence,
		ValueRepresentation:    tag.VRSequence,
		RawValueRepresentation: "SQ",
		Value:                  badVal,
	}

	_, mErr, panicked := jsonMarshalRecoverTest(badElem)
	if panicked {
		t.Errorf("nil sequence item caused panic instead of clean JSON marshal error")
	} else if mErr == nil {
		t.Errorf("expected non-nil error for nil sequence item, got nil")
	} else if !strings.Contains(mErr.Error(), "nil") {
		t.Errorf("expected helpful error mentioning nil item, got %v", mErr)
	}

	// Same nil sequence item error route for UN undefined-length sequence items:
	unNilItemVal := &sequencesValue{value: []*SequenceItemValue{nil}}
	unNilItem := &Element{Tag: tag.Tag{Group: 0x0045, Element: 0x1012}, ValueRepresentation: tag.VRUnknown, RawValueRepresentation: "UN", Value: unNilItemVal}
	_, mErrUN, unPanicked := jsonMarshalRecoverTest(unNilItem)
	if unPanicked {
		t.Errorf("UN nil sequence item caused panic instead of clean JSON marshal error")
	} else if mErrUN == nil {
		t.Errorf("expected non-nil error for UN nil sequence item")
	}

	// Non-sequence UN element with non-byte value content must return an error:
	unStringVals := newJSONTestElement(t, tag.Tag{Group: 0x0011, Element: 0x0011}, "UN", []string{"not bytes"})
	if _, err := json.Marshal(unStringVals); err == nil {
		t.Errorf("expected type error for UN element with non-byte []string value")
	}
}
