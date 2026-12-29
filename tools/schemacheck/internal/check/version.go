package check

import (
	"bytes"
	"fmt"
	"regexp"
	"strconv"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/descriptorpb"
)

const NoRelease = "none"

var (
	tagPattern          *regexp.Regexp
	versionMajorPattern *regexp.Regexp
)

func init() {
	tagPattern = regexp.MustCompile(`^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$`)
	versionMajorPattern = regexp.MustCompile(`^(0|[1-9][0-9]*)\n$`)
}

type Version struct {
	Major int
	Minor int
	Patch int
}

func (v Version) String() string {
	return fmt.Sprintf("v%d.%d.%d", v.Major, v.Minor, v.Patch)
}

type Snapshot struct {
	Image     File
	Catalogue File
}

type Signals struct {
	Breaking          bool
	GenerationChanged bool
}

type change int

const (
	changeNone change = iota
	changePatch
	changeMinor
)

func ParseTag(tag string) (Version, error) {
	m := tagPattern.FindStringSubmatch(tag)
	if m == nil {
		return Version{}, fmt.Errorf("%q is not of the form vMAJOR.MINOR.PATCH", tag)
	}
	var parts [3]int
	for i, s := range m[1:] {
		n, err := strconv.Atoi(s)
		if err != nil {
			return Version{}, fmt.Errorf("%q: %w", tag, err)
		}
		parts[i] = n
	}
	return Version{Major: parts[0], Minor: parts[1], Patch: parts[2]}, nil
}

func ParseVersionMajor(data []byte) (int, error) {
	m := versionMajorPattern.FindSubmatch(data)
	if m == nil {
		return 0, fmt.Errorf("holds %q; expected one non-negative integer without leading zeros and a newline", data)
	}
	n, err := strconv.Atoi(string(m[1]))
	if err != nil {
		return 0, fmt.Errorf("holds %q: %w", m[1], err)
	}
	return n, nil
}

// NextVersion reads base and head only when there is a last tag and VERSION_MAJOR equals its major.
func NextVersion(lastTag string, versionMajor File, signals Signals, base, head Snapshot) (string, []Problem) {
	major, err := ParseVersionMajor(versionMajor.Data)
	if err != nil {
		return "", []Problem{{Where: versionMajor.Name, What: err.Error()}}
	}
	if lastTag == "" {
		if major == 0 {
			return Version{Major: 0, Minor: 1}.String(), nil
		}
		return Version{Major: major}.String(), nil
	}
	last, err := ParseTag(lastTag)
	if err != nil {
		return "", []Problem{{Where: "last tag", What: err.Error()}}
	}

	switch {
	case major > last.Major:
		return Version{Major: major}.String(), nil
	case major < last.Major:
		return "", []Problem{{
			Where: versionMajor.Name,
			What:  fmt.Sprintf("holds %d, below the major version %d of the last tag %s", major, last.Major, lastTag),
		}}
	case signals.Breaking:
		return "", []Problem{{
			Where: versionMajor.Name,
			What:  fmt.Sprintf("buf breaking reports a breaking change since %s; a breaking change needs VERSION_MAJOR raised", lastTag),
		}}
	}

	c, problems := classifyChange(base, head)
	if len(problems) > 0 {
		return "", problems
	}
	if c == changeNone && signals.GenerationChanged {
		c = changePatch
	}
	switch c {
	case changeMinor:
		return Version{Major: last.Major, Minor: last.Minor + 1}.String(), nil
	case changePatch:
		return Version{Major: last.Major, Minor: last.Minor, Patch: last.Patch + 1}.String(), nil
	default:
		return NoRelease, nil
	}
}

func classifyChange(base, head Snapshot) (change, []Problem) {
	var problems []Problem
	baseSet, err := decodeImage(base.Image.Data)
	if err != nil {
		problems = append(problems, Problem{Where: base.Image.Name, What: err.Error()})
	}
	headSet, err := decodeImage(head.Image.Data)
	if err != nil {
		problems = append(problems, Problem{Where: head.Image.Name, What: err.Error()})
	}
	if len(problems) > 0 {
		return changeNone, problems
	}

	headImage, err := imageFromSet(head.Image.Name, headSet)
	if err != nil {
		return changeNone, []Problem{{Where: head.Image.Name, What: err.Error()}}
	}
	md, err := catalogueDescriptor(headImage)
	if err != nil {
		return changeNone, []Problem{{Where: head.Image.Name, What: err.Error()}}
	}
	baseCatalogue, err := parseCatalogue(md, base.Catalogue.Data, false)
	if err != nil {
		problems = append(problems, Problem{Where: base.Catalogue.Name, What: "does not parse as " + string(catalogueMessage) + " of " + head.Image.Name + ": " + err.Error()})
	}
	headCatalogue, err := parseCatalogue(md, head.Catalogue.Data, false)
	if err != nil {
		problems = append(problems, Problem{Where: head.Catalogue.Name, What: "does not parse as " + string(catalogueMessage) + ": " + err.Error()})
	}
	if len(problems) > 0 {
		return changeNone, problems
	}

	switch {
	case !sameFiles(baseSet, headSet, contractOnly) || !proto.Equal(baseCatalogue, headCatalogue):
		return changeMinor, nil
	case !sameFiles(baseSet, headSet, asBuilt) ||
		!bytes.Equal(base.Catalogue.Data, head.Catalogue.Data):
		return changePatch, nil
	default:
		return changeNone, nil
	}
}

// contractOnly also drops unknown fields, which in a buf image carry build metadata, not schema.
func contractOnly(f *descriptorpb.FileDescriptorProto) *descriptorpb.FileDescriptorProto {
	c := proto.CloneOf(f)
	c.SourceCodeInfo = nil
	c.ProtoReflect().SetUnknown(nil)
	return c
}

func asBuilt(f *descriptorpb.FileDescriptorProto) *descriptorpb.FileDescriptorProto {
	return f
}

func sameFiles(a, b *descriptorpb.FileDescriptorSet, view func(*descriptorpb.FileDescriptorProto) *descriptorpb.FileDescriptorProto) bool {
	byNameA, byNameB := filesByName(a), filesByName(b)
	if len(a.GetFile()) != len(b.GetFile()) || len(byNameA) != len(byNameB) {
		return false
	}
	for name, fa := range byNameA {
		fb, ok := byNameB[name]
		if !ok || !proto.Equal(view(fa), view(fb)) {
			return false
		}
	}
	return true
}

func filesByName(set *descriptorpb.FileDescriptorSet) map[string]*descriptorpb.FileDescriptorProto {
	byName := make(map[string]*descriptorpb.FileDescriptorProto, len(set.GetFile()))
	for _, f := range set.GetFile() {
		byName[f.GetName()] = f
	}
	return byName
}
