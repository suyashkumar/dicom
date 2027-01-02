package dicom

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/suyashkumar/dicom/pkg/tag"
)

// dicomJSONAttribute represents one PS3.18 F.2.2 attribute object: an "vr" member and
// at most one of "Value" or "InlineBinary" (BulkDataURI is not emitted without a bulk
// data endpoint). Empty attributes intentionally omit value members per PS3.18 F.2.5.
type dicomJSONAttribute struct {
	VR           string `json:"vr"`
	Value        any    `json:"Value,omitempty"`
	InlineBinary string `json:"InlineBinary,omitempty"`
}

// dicomJSONPersonName encodes PS3.18 F.2.2 non-empty Person Name (PN) component groups.
type dicomJSONPersonName struct {
	Alphabetic  string `json:"Alphabetic,omitempty"`
	Ideographic string `json:"Ideographic,omitempty"`
	Phonetic    string `json:"Phonetic,omitempty"`
}

// MarshalJSON encodes the Dataset as a DICOM JSON Model object per DICOM PS3.18
// Annex F (section F.2): a flat JSON object mapping 8-character uppercase hexadecimal
// tag strings onto attribute objects ({ "vr", "Value" } / { "vr", "InlineBinary" }).
// Attribute keys are sorted lexicographically ascending by encoding/json's map key
// ordering, and group length attributes (gggg,0000) are omitted per section F.2.2.
//
// Binary VRs (OB, OD, OF, OL, OV, OW, UN) and Pixel Data are inlined as base64-encoded
// InlineBinary strings (or emitted with only "vr" when empty or pixel data was skipped).
// DS and IS string values are serialized as strings (Table F.2.3-1 explicitly permits
// Number or String for DS, IS, SV and UV to preserve precision and original format).
// Value receiver ensures both Dataset values (ParseFile and Parse return values) and *Dataset pointers marshal through encoding/json into the standard model.
func (d Dataset) MarshalJSON() ([]byte, error) {
	obj, err := dicomJSONDataSetMap(d.Elements)
	if err != nil {
		return nil, err
	}
	return json.Marshal(obj)
}

// MarshalJSON encodes the Element as a single DICOM JSON attribute object
// (see Dataset.MarshalJSON for the enclosing tag-keyed dataset mapping). A standalone
// element has no tag key of its own inside its attribute object, matching PS3.18 F.2.2.
// Using value receivers ensures both Dataset values (as returned by ParseFile and Parse)
// and *Dataset pointers serialize as DICOM JSON via encoding/json.
func (e Element) MarshalJSON() ([]byte, error) {
	attr, err := dicomJSONAttributeForElement(&e)
	if err != nil {
		return nil, fmt.Errorf("element %s: %w", formatDICOMJSONTagKey(e.Tag), err)
	}
	return json.Marshal(attr)
}

func formatDICOMJSONTagKey(t tag.Tag) string {
	return fmt.Sprintf("%04X%04X", t.Group, t.Element)
}

func dicomJSONDataSetMap(elements []*Element) (map[string]dicomJSONAttribute, error) {
	out := make(map[string]dicomJSONAttribute, len(elements))
	for _, elem := range elements {
		if elem == nil {
			return nil, fmt.Errorf("cannot encode nil element in DICOM JSON dataset")
		}
		// PS3.18 F.2.2: Group Length (gggg,0000) attributes shall not be included.
		if elem.Tag.Element == 0x0000 {
			continue
		}
		key := formatDICOMJSONTagKey(elem.Tag)
		if _, exists := out[key]; exists {
			return nil, fmt.Errorf("duplicate tag %s in DICOM JSON object is ambiguous", key)
		}
		attr, err := dicomJSONAttributeForElement(elem)
		if err != nil {
			return nil, fmt.Errorf("tag %s: %w", key, err)
		}
		out[key] = attr
	}
	return out, nil
}

func dicomJSONElementVR(elem *Element) string {
	if elem.RawValueRepresentation != "" {
		return elem.RawValueRepresentation
	}
	if info, err := tag.Find(elem.Tag); err == nil && len(info.VRs) > 0 {
		return info.VRs[0]
	}
	switch elem.ValueRepresentation {
	case tag.VRBytes:
		return "OB"
	case tag.VRString:
		return "LT"
	case tag.VRUInt16List:
		return "US"
	case tag.VRUInt32List:
		return "UL"
	case tag.VRInt16List:
		return "SS"
	case tag.VRInt32List:
		return "SL"
	case tag.VRFloat32List:
		return "FL"
	case tag.VRFloat64List:
		return "FD"
	case tag.VRSequence, tag.VRItem:
		return "SQ"
	case tag.VRTagList:
		return "AT"
	case tag.VRDate:
		return "DA"
	case tag.VRPixelData:
		return "OW"
	case tag.VRStringList:
		return "LO"
	default:
		return "UN"
	}
}

func dicomJSONAttributeForElement(elem *Element) (dicomJSONAttribute, error) {
	attr := dicomJSONAttribute{VR: dicomJSONElementVR(elem)}
	if elem.Value == nil {
		return attr, fmt.Errorf("element has nil Value")
	}

	// PixelData is represented as a structured PixelDataInfo value in this library rather than a plain []byte.
	if elem.Value.ValueType() == PixelData && (attr.VR == "OB" || attr.VR == "OW" || attr.VR == "UN") {
		info := elem.Value.GetValue().(PixelDataInfo)
		data, err := pixelDataInlineBytes(info)
		if err != nil {
			return attr, err
		}
		if len(data) > 0 {
			attr.InlineBinary = base64.StdEncoding.EncodeToString(data)
		}
		return attr, nil
	}

	switch attr.VR {
	case "OB", "OD", "OF", "OL", "OV", "OW":
		data, ok := elem.Value.GetValue().([]byte)
		if !ok {
			return attr, fmt.Errorf("cannot encode non-byte data %T (value type %v) for binary VR %s as InlineBinary", elem.Value.GetValue(), elem.Value.ValueType(), attr.VR)
		}
		if len(data) > 0 {
			attr.InlineBinary = base64.StdEncoding.EncodeToString(data)
		}
	case "UN":
		// PS3.5 Part 5 6.2.2: unknown VR elements with undefined length are encoded
		// using Sequence encoding rules, and this reader parses them into sequencesValue
		// (see read.go VRUnknown branch). DICOM JSON only uses SQ for item arrays, so emit
		// "vr": "SQ" with their item objects (see read.go comment on replacing UN with SQ).
		if elem.Value.ValueType() == Sequences {
			seqMaps, err := dicomJSONSequenceItems(elem.Value)
			if err != nil {
				return attr, err
			}
			attr.VR = "SQ"
			if len(seqMaps) > 0 {
				attr.Value = seqMaps
			}
			return attr, nil
		}
		data, ok := elem.Value.GetValue().([]byte)
		if !ok {
			return attr, fmt.Errorf("cannot encode non-byte data %T (value type %v) for UN VR as InlineBinary", elem.Value.GetValue(), elem.Value.ValueType())
		}
		if len(data) > 0 {
			attr.InlineBinary = base64.StdEncoding.EncodeToString(data)
		}
	case "SQ":
		seqMaps, err := dicomJSONSequenceItems(elem.Value)
		if err != nil {
			return attr, err
		}
		if len(seqMaps) > 0 {
			attr.Value = seqMaps
		}
	case "AT":
		// AT VR values in this package are stored as flat 16-bit group/element words ([]int).
		words, ok := elem.Value.GetValue().([]int)
		if !ok {
			return attr, fmt.Errorf("expected []int words for AT VR, got %T", elem.Value.GetValue())
		}
		if len(words) == 0 {
			return attr, nil
		}
		if len(words)%2 != 0 {
			return attr, fmt.Errorf("AT value must contain group/element pairs (even integer count), got %d", len(words))
		}
		tags := make([]string, 0, len(words)/2)
		for i := 0; i < len(words); i += 2 {
			g, el := words[i], words[i+1]
			if g < 0 || g > 0xFFFF || el < 0 || el > 0xFFFF {
				return attr, fmt.Errorf("AT word out of uint16 range at position %d: (%d, %d)", i, g, el)
			}
			tags = append(tags, fmt.Sprintf("%04X%04X", g, el))
		}
		attr.Value = tags
	case "PN":
		vals, ok := elem.Value.GetValue().([]string)
		if !ok {
			return attr, fmt.Errorf("expected []string value for PN VR, got %T", elem.Value.GetValue())
		}
		pnValues, nonEmpty, err := dicomJSONPersonNames(vals)
		if err != nil {
			return attr, err
		}
		if nonEmpty {
			attr.Value = pnValues
		}
	case "IS", "DS", "SV", "UV":
		// PS3.18 Table F.2.3-1 explicitly allows either JSON Number or JSON String for these VRs to preserve precision.
		switch raw := elem.Value.GetValue().(type) {
		case []string:
			vals, nonEmpty := dicomJSONStringArray(raw)
			if nonEmpty {
				attr.Value = vals
			}
		case []int:
			if len(raw) > 0 {
				attr.Value = raw
			}
		case []float64:
			if len(raw) > 0 {
				attr.Value = raw
			}
		default:
			return attr, fmt.Errorf("cannot encode value %T as number/string JSON values for VR %s", raw, attr.VR)
		}
	case "US", "UL", "SS", "SL", "FL", "FD":
		switch raw := elem.Value.GetValue().(type) {
		case []int:
			if len(raw) > 0 {
				attr.Value = raw
			}
		case []float64:
			if len(raw) > 0 {
				attr.Value = raw
			}
		default:
			return attr, fmt.Errorf("cannot encode value %T for numeric VR %s", raw, attr.VR)
		}
	default:
		// String VRs (AE, AS, CS, DA, DT, LO, LT, SH, ST, TM, UC, UI, UR, UT etc.) map to JSON String arrays.
		vals, ok := elem.Value.GetValue().([]string)
		if !ok {
			return attr, fmt.Errorf("expected string slice value for VR %s, got %T", attr.VR, elem.Value.GetValue())
		}
		arr, nonEmpty := dicomJSONStringArray(vals)
		if nonEmpty {
			attr.Value = arr
		}
	}
	return attr, nil
}

// dicomJSONStringArray maps strings to Value array values, turning empty string
// components into JSON null per PS3.18 F.2.5 and returning nonEmpty=false when all
// components are empty (in which case the attribute omits Value altogether).
func dicomJSONStringArray(vals []string) ([]any, bool) {
	arr := make([]any, len(vals))
	nonEmpty := false
	for i, s := range vals {
		if s == "" {
			arr[i] = nil
			continue
		}
		arr[i] = s
		nonEmpty = true
	}
	return arr, nonEmpty
}

func dicomJSONPersonNames(vals []string) ([]any, bool, error) {
	// First determine if any person name value has non-empty text after removing trailing DICOM space padding.
	nonEmpty := false
	for _, s := range vals {
		if strings.Trim(s, " \000") != "" {
			nonEmpty = true
			break
		}
	}
	if !nonEmpty {
		return nil, false, nil
	}

	out := make([]any, len(vals))
	for i, raw := range vals {
		s := strings.Trim(raw, " \000")
		if s == "" {
			out[i] = nil // Multi-valued empty entries are JSON null per PS3.18 F.2.5.
			continue
		}
		groups := strings.Split(s, "=")
		if len(groups) > 3 {
			return nil, false, fmt.Errorf("invalid PN value %q: more than 3 component groups", s)
		}
		pn := dicomJSONPersonName{Alphabetic: groups[0]}
		if len(groups) > 1 {
			pn.Ideographic = groups[1]
		}
		if len(groups) > 2 {
			pn.Phonetic = groups[2]
		}
		out[i] = pn
	}
	return out, true, nil
}

func dicomJSONSequenceItems(value Value) ([]map[string]dicomJSONAttribute, error) {
	items, ok := value.GetValue().([]*SequenceItemValue)
	if !ok {
		return nil, fmt.Errorf("expected sequence items []*SequenceItemValue, got %T (value type %v)", value.GetValue(), value.ValueType())
	}
	if len(items) == 0 {
		return nil, nil // Empty sequence omits Value per PS3.18 F.2.5.
	}
	seqMaps := make([]map[string]dicomJSONAttribute, 0, len(items))
	for idx, item := range items {
		if item == nil {
			return nil, fmt.Errorf("sequence item %d is nil, cannot encode as JSON object", idx)
		}
		itemElems := item.GetValue().([]*Element)
		itemMap, err := dicomJSONDataSetMap(itemElems)
		if err != nil {
			return nil, fmt.Errorf("sequence item %d: %w", idx, err)
		}
		seqMaps = append(seqMaps, itemMap)
	}
	return seqMaps, nil
}

// packOneBitSamples serializes 1-bit pixel samples to packed octets as ordered by
// read.go fillBufferSingleBitAllocated (first sample goes at bit 7, down to bit 0 in
// each byte, making this the exact inverse of the library's reader). Any trailing
// partial byte's unused low bits remain zero-padded.
func packOneBitSamples(samples []int) []byte {
	out := make([]byte, (len(samples)+7)/8)
	for i, v := range samples {
		if v != 0 {
			out[i/8] |= byte(1) << uint(7-(i%8))
		}
	}
	return out
}

func pixelDataInlineBytes(info PixelDataInfo) ([]byte, error) {
	// If pixel data was read without processing into frames, preserve the exact original DICOM Value Field bytes.
	if len(info.UnprocessedValueData) > 0 {
		return info.UnprocessedValueData, nil
	}
	if info.IntentionallySkipped || len(info.Frames) == 0 {
		return nil, nil
	}
	var buf bytes.Buffer
	for _, fr := range info.Frames {
		if fr == nil {
			return nil, fmt.Errorf("pixel data contains a nil frame")
		}
		if fr.Encapsulated {
			buf.Write(fr.EncapsulatedData.Data)
			continue
		}
		if fr.NativeData == nil {
			return nil, fmt.Errorf("pixel data native frame data is nil")
		}
		rawSlice := fr.NativeData.RawDataSlice()
		if bitSamples, ok := rawSlice.([]int); ok {
			// 1-bit native frames are stored as []int sample values (read.go bitsAllocated==1).
			buf.Write(packOneBitSamples(bitSamples))
			continue
		}
		if err := binary.Write(&buf, binary.LittleEndian, rawSlice); err != nil {
			return nil, fmt.Errorf("encoding native pixel data bytes: %w", err)
		}
	}
	return buf.Bytes(), nil
}
