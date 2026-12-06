// Package tag enumerates element tags defined in the DICOM standard.
//
// ftp://medical.nema.org/medical/dicom/2011/11_06pu.pdf
package tag

//go:generate ./generate_tag_definitions.py
//go:generate stringer -type VRKind

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
)

const (
	// GroupSeqItem is the tag group for a sequence item.
	GroupSeqItem = 0xFFFE
	// UnknownVR indicates an unknown VR.
	UnknownVR = "UN"
	// VLUndefinedLength is the VL used to indicated undefined length.
	VLUndefinedLength uint32 = 0xffffffff
)

// Tag is a <group, element> tuple that identifies an element type in a DICOM
// file. List of standard tags are defined in tag_definitions.go. See also:
// https://dicom.nema.org/medical/dicom/current/output/html/part06.html#chapter_6
type Tag struct {
	// Group and element are results of parsing the hex-pair tag, such as
	// (1000,1008)
	Group   uint16
	Element uint16
}

// Compare returns -1, 0, or 1 if t<other, t==other, t>other, respectively.
// Tags are ordered first by Group, then by Element.
func (t Tag) Compare(other Tag) int {
	if t.Equals(other) {
		return 0
	}
	if t.Uint32() < other.Uint32() {
		return -1
	}
	return 1
}

// Equals returns true if this tag equals the provided tag.
func (t Tag) Equals(other Tag) bool {
	return t.Uint32() == other.Uint32()
}

// Uint32 returns the tag as a uint32 representing the hexadecimal number 0xggggeeee.
func (t Tag) Uint32() uint32 {
	return (uint32(t.Group) << 16) | uint32(t.Element)
}

// IsPrivate indicates if the input group is part of a private tag.
func IsPrivate(group uint16) bool {
	return group%2 == 1
}

const hexDigits = "0123456789abcdef"

func formatTag(buf *[11]byte, t Tag) {
	buf[0] = '('
	buf[1] = hexDigits[t.Group>>12]
	buf[2] = hexDigits[(t.Group>>8)&0xf]
	buf[3] = hexDigits[(t.Group>>4)&0xf]
	buf[4] = hexDigits[t.Group&0xf]
	buf[5] = ','
	buf[6] = hexDigits[t.Element>>12]
	buf[7] = hexDigits[(t.Element>>8)&0xf]
	buf[8] = hexDigits[(t.Element>>4)&0xf]
	buf[9] = hexDigits[t.Element&0xf]
	buf[10] = ')'
}

// String returns a string of form "(0008,1234)", where 0x0008 is t.Group,
// 0x1234 is t.Element.
func (t Tag) String() string {
	var buf [11]byte
	formatTag(&buf, t)
	return string(buf[:])
}

// Tags represents a set of Tag structs.
type Tags []*Tag

// Contains returns true if the passed in tag exists within the Tags.
func (t Tags) Contains(item *Tag) bool {
	for _, elem := range t {
		if elem.Equals(*item) {
			return true
		}
	}
	return false
}

// Info stores detailed information about a Tag defined in the DICOM
// standard.
type Info struct {
	Tag Tag
	// List of all possible data encodings for this tag, e.g., "UL", "CS", etc.
	// At least one entry is present.
	VRs []string
	// Human-readable name of the tag appropriately formatted for printing, e.g., "Pixel Data"
	Name string
	// Human-readable identifier of the tag, e.g., "PixelData"
	Keyword string
	// Cardinality (# of values expected in the element)
	VM string
	// Whether the tag is retired.
	Retired bool
}

// MetadataGroup is the value of Tag.Group for metadata tags.
const MetadataGroup = 0x0002

// VRKind defines the golang encoding of a VR.
type VRKind int

const (
	// VRStringList means the element stores a list of strings
	VRStringList VRKind = iota
	// VRBytes means the element stores a []byte
	VRBytes
	// VRString means the element stores a string
	VRString
	// VRUInt16List means the element stores a list of uint16s
	VRUInt16List
	// VRUInt32List means the element stores a list of uint32s
	VRUInt32List
	// VRInt16List means the element stores a list of int16s
	VRInt16List
	// VRInt32List element stores a list of int32s
	VRInt32List
	// VRFloat32List element stores a list of float32s
	VRFloat32List
	// VRFloat64List element stores a list of float64s
	VRFloat64List
	// VRSequence means the element stores a list of *Elements, w/ TagItem
	VRSequence
	// VRItem means the element stores a list of *Elements
	VRItem
	// VRTagList element stores a list of Tags
	VRTagList
	// VRDate means the element stores a date string. Use ParseDate() to
	// parse the date string.
	VRDate
	// VRPixelData means the element stores a PixelDataInfo
	VRPixelData
	// VRUnknown means the VR of the element is unknown (possibly a private
	// element seen while reading DICOMs in implicit transfer syntax).
	VRUnknown
)

// GetVRKind returns the golang value encoding of an element with <tag, vr>.
func GetVRKind(tag Tag, vr string) VRKind {
	if tag == Item {
		return VRItem
	} else if tag == PixelData {
		return VRPixelData
	}
	switch vr {
	case "DA":
		return VRDate
	case "AT":
		return VRTagList
	case "OW", "OB":
		return VRBytes
	case "LT", "UT":
		return VRString
	case "UL":
		return VRUInt32List
	case "SL":
		return VRInt32List
	case "US":
		return VRUInt16List
	case "SS":
		return VRInt16List
	case "FL":
		return VRFloat32List
	case "FD":
		return VRFloat64List
	case "SQ":
		return VRSequence
	case "UN":
		return VRUnknown
	default:
		return VRStringList
	}
}

var genericGroupLengthVRs = []string{"UL"}

// Lookup finds information about the given tag without allocating an error
// when the tag is not found in the dictionary.
func Lookup(tag Tag) (Info, bool) {
	entry, ok := tagDict[tag]
	if !ok {
		// (0000-u-ffff,0000)	UL	GenericGroupLength	1	GENERIC
		if tag.Group%2 == 0 && tag.Element == 0x0000 {
			return Info{tag, genericGroupLengthVRs, "Generic Group Length", "GenericGroupLength", "1", false}, true
		}
		return Info{}, false
	}
	return entry, true
}

// Find finds information about the given tag. If the tag is not part of
// the DICOM standard, or is retired from the standard, it returns an error.
func Find(tag Tag) (Info, error) {
	entry, ok := Lookup(tag)
	if !ok {
		return Info{}, fmt.Errorf("could not find tag (0x%x, 0x%x) in dictionary", tag.Group, tag.Element)
	}
	return entry, nil
}

// MustFind is like Find, but panics on error.
func MustFind(tag Tag) Info {
	e, err := Find(tag)
	if err != nil {
		panic(fmt.Sprintf("tag %v not found: %s", tag, err))
	}
	return e
}

// FindByKeyword finds information about the tag with the given name. If the tag is
// not part of the DICOM standard, or is retired from the standard, it returns
// an error.
//
// Example: FindTagByKeyword("TransferSyntaxUID")
func FindByKeyword(keyword string) (Info, error) {
	for _, ent := range tagDict {
		if ent.Keyword == keyword || ent.Name == keyword {
			return ent, nil
		}
	}
	return Info{}, fmt.Errorf("could not find tag with name %s", keyword)
}

// FindByName finds information about the tag with the given name. If the tag is
// not part of the DICOM standard, or is retired from the standard, it returns
// an error.
// Deprecated: use FindByKeyword instead.
func FindByName(name string) (Info, error) {
	return FindByKeyword(name)
}

// DebugString returns a human-readable diagnostic string for the tag, in format
// "(group, elem)[name]".
func DebugString(tag Tag) string {
	var suffix string
	if e, ok := Lookup(tag); ok {
		suffix = e.Keyword
	} else if IsPrivate(tag.Group) {
		suffix = "private"
	} else {
		suffix = "??"
	}
	var stackBuf [64]byte
	var buf []byte
	total := 11 + 1 + len(suffix) + 1
	if total <= len(stackBuf) {
		buf = stackBuf[:total]
	} else {
		buf = make([]byte, total)
	}
	formatTag((*[11]byte)(buf[:11]), tag)
	buf[11] = '['
	copy(buf[12:], suffix)
	buf[total-1] = ']'
	return string(buf)
}

// Split a tag into a group and element, represented as a hex value
// TODO: support group ranges (6000-60FF,0803)
func parseTag(tag string) (Tag, error) {
	parts := strings.Split(strings.Trim(tag, "()"), ",")
	group, err := strconv.ParseInt(parts[0], 16, 0)
	if err != nil {
		return Tag{}, err
	}
	elem, err := strconv.ParseInt(parts[1], 16, 0)
	if err != nil {
		return Tag{}, err
	}
	return Tag{Group: uint16(group), Element: uint16(elem)}, nil
}

// Add adds a custom tag to the list of registered tags. This enables users to work around missing tag definitions
// and to create private tags.
// If force == true existing tags will be overwritten.
// Otherwise an error is returned when attempting to add an already existing tag.
func Add(info Info, force bool) error {
	_, found := tagDict[info.Tag]
	if found && !force {
		return errors.New("tag already exists")
	}
	tagDict[info.Tag] = info
	return nil
}
