package check

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"slices"
	"strconv"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protodesc"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/descriptorpb"
)

// frozenFieldsCatalogue describes only the catalogue fields the frozen check reads, because that
// check receives no image; a release's catalogue may carry fields this subset lacks.
var frozenFieldsCatalogue = mustFrozenFieldsCatalogue()

func mustFrozenFieldsCatalogue() protoreflect.MessageDescriptor {
	str := descriptorpb.FieldDescriptorProto_TYPE_STRING.Enum()
	optional := descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum()
	field := func(name string, number int32) *descriptorpb.FieldDescriptorProto {
		return &descriptorpb.FieldDescriptorProto{Name: proto.String(name), Number: proto.Int32(number), Label: optional, Type: str}
	}
	file := &descriptorpb.FileDescriptorProto{
		Name:    proto.String("schemacheck/catalogue_frozen_fields.proto"),
		Package: proto.String(string(catalogueMessage.Parent())),
		Syntax:  proto.String("proto3"),
		MessageType: []*descriptorpb.DescriptorProto{
			{
				Name: proto.String(string(catalogueMessage.Name())),
				Field: []*descriptorpb.FieldDescriptorProto{{
					Name:     proto.String(string(entriesField)),
					Number:   proto.Int32(1),
					Label:    descriptorpb.FieldDescriptorProto_LABEL_REPEATED.Enum(),
					Type:     descriptorpb.FieldDescriptorProto_TYPE_MESSAGE.Enum(),
					TypeName: proto.String("." + string(catalogueMessage.Parent()) + ".Entry"),
				}},
			},
			{
				Name: proto.String("Entry"),
				Field: []*descriptorpb.FieldDescriptorProto{
					field("vendor", 1),
					field("app_version", 2),
					field("schema_revision", 3),
					field("step_message", 4),
					field("metadata_message", 5),
					field("source_sha256", 6),
					{
						Name:   proto.String(string(laterVersionsField)),
						Number: proto.Int32(7),
						Label:  optional,
						Type:   descriptorpb.FieldDescriptorProto_TYPE_BOOL.Enum(),
					},
				},
			},
		},
	}
	fd, err := protodesc.NewFile(file, nil)
	if err != nil {
		panic(fmt.Sprintf("building the catalogue frozen-field descriptor: %v", err))
	}
	return fd.Messages().ByName(catalogueMessage.Name())
}

func CheckFrozen(base, head Release, allowRemoval bool) []Problem {
	baseEntries, err := parseEntries(frozenFieldsCatalogue, base.Catalogue.Data, true)
	if err != nil {
		return []Problem{{Where: base.Catalogue.Name, What: "does not parse as " + string(catalogueMessage) + ": " + err.Error()}}
	}

	var problems []Problem
	headEntries, err := parseEntries(frozenFieldsCatalogue, head.Catalogue.Data, true)
	if err != nil {
		problems = append(problems, Problem{Where: head.Catalogue.Name, What: "does not parse as " + string(catalogueMessage) + ": " + err.Error()})
	} else {
		problems = append(problems, releasedEntries(base.Catalogue.Name, baseEntries, head.Catalogue.Name, headEntries, allowRemoval)...)
	}

	dirs, dirProblems := frozenRevisions(base.Catalogue.Name, baseEntries)
	problems = append(problems, dirProblems...)
	released, releasedProblems := releasedRevisionDirs(base.Root)
	problems = append(problems, releasedProblems...)
	dirs = slices.Compact(slices.Sorted(slices.Values(append(dirs, released...))))
	for _, dir := range dirs {
		problems = append(problems, checkFrozenRevision(base.Root, head.Root, dir, allowRemoval)...)
	}
	return problems
}

func releasedEntries(baseName string, base []Entry, headName string, head []Entry, allowRemoval bool) []Problem {
	kept := make(map[entryKey]Entry, len(head))
	for _, e := range head {
		if _, seen := kept[e.key()]; !seen {
			kept[e.key()] = e
		}
	}
	var problems []Problem
	for i, released := range base {
		where := entryWhere(baseName, i, released)
		now, ok := kept[released.key()]
		if !ok {
			if !allowRemoval {
				problems = append(problems, Problem{
					Where: where,
					What:  fmt.Sprintf("released entry is missing from %s; removal needs a major release (--allow-removal)", headName),
				})
			}
			continue
		}
		for _, f := range []struct {
			name     string
			released string
			now      string
		}{
			{"schema_revision", released.SchemaRevision, now.SchemaRevision},
			{"step_message", released.StepMessage, now.StepMessage},
			{"metadata_message", released.MetadataMessage, now.MetadataMessage},
			{"source_sha256", released.SourceSHA256, now.SourceSHA256},
			{string(laterVersionsField), strconv.FormatBool(released.LaterVersions), strconv.FormatBool(now.LaterVersions)},
		} {
			if f.released != f.now {
				problems = append(problems, Problem{
					Where: where,
					What:  fmt.Sprintf("%s of a released entry changed from %q to %q in %s", f.name, f.released, f.now, headName),
				})
			}
		}
	}
	return problems
}

func frozenRevisions(catalogue string, entries []Entry) ([]string, []Problem) {
	var dirs []string
	var problems []Problem
	for i, e := range entries {
		dir, ok := e.revisionDir()
		if !ok {
			problems = append(problems, Problem{
				Where: entryWhere(catalogue, i, e),
				What:  fmt.Sprintf("vendor %q and schema_revision %q do not name a revision directory", e.Vendor, e.SchemaRevision),
			})
			continue
		}
		dirs = append(dirs, dir)
	}
	slices.Sort(dirs)
	return slices.Compact(dirs), problems
}

// releasedRevisionDirs freezes every revision directory of every vendor in the base tree,
// catalogued or not.
func releasedRevisionDirs(base Dir) ([]string, []Problem) {
	vendors, err := fs.ReadDir(base.FS, vendorRoot)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, []Problem{{Where: path.Join(base.Name, vendorRoot), What: "cannot read: " + err.Error()}}
	}
	var dirs []string
	var problems []Problem
	for _, v := range vendors {
		if !v.IsDir() {
			continue
		}
		vendorDir := path.Join(vendorRoot, v.Name())
		revisions, err := fs.ReadDir(base.FS, vendorDir)
		if err != nil {
			problems = append(problems, Problem{Where: path.Join(base.Name, vendorDir), What: "cannot read: " + err.Error()})
			continue
		}
		for _, r := range revisions {
			if r.IsDir() {
				dirs = append(dirs, path.Join(vendorDir, r.Name()))
			}
		}
	}
	return dirs, problems
}

func checkFrozenRevision(base, head Dir, dir string, allowRemoval bool) []Problem {
	baseFiles, err := readTree(base.FS, dir)
	if errors.Is(err, errNoTree) {
		return []Problem{{Where: path.Join(base.Name, dir), What: "revision directory referenced by the base catalogue does not exist"}}
	}
	if err != nil {
		return []Problem{{Where: path.Join(base.Name, dir), What: err.Error()}}
	}

	headFiles, err := readTree(head.FS, dir)
	if errors.Is(err, errNoTree) {
		if allowRemoval {
			return nil
		}
		return []Problem{{Where: path.Join(head.Name, dir), What: "released revision directory was removed; removal needs a major release (--allow-removal)"}}
	}
	if err != nil {
		return []Problem{{Where: path.Join(head.Name, dir), What: err.Error()}}
	}

	names := make([]string, 0, len(baseFiles)+len(headFiles))
	for name := range baseFiles {
		names = append(names, name)
	}
	for name := range headFiles {
		if _, inBase := baseFiles[name]; !inBase {
			names = append(names, name)
		}
	}
	slices.Sort(names)

	var problems []Problem
	for _, name := range names {
		baseData, inBase := baseFiles[name]
		headData, inHead := headFiles[name]
		switch {
		case !inHead:
			problems = append(problems, Problem{Where: path.Join(head.Name, name), What: "file of released revision " + dir + " was removed"})
		case !inBase:
			problems = append(problems, Problem{Where: path.Join(head.Name, name), What: "file added to released revision " + dir})
		case !bytes.Equal(baseData, headData):
			problems = append(problems, Problem{Where: path.Join(head.Name, name), What: "file of released revision " + dir + " was changed"})
		}
	}
	return problems
}

var errNoTree = errors.New("directory does not exist")

func readTree(fsys fs.FS, dir string) (map[string][]byte, error) {
	info, err := fs.Stat(fsys, dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, errNoTree
	}
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("%s is not a directory", dir)
	}
	files := make(map[string][]byte)
	err = fs.WalkDir(fsys, dir, func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		data, err := fs.ReadFile(fsys, name)
		if err != nil {
			return err
		}
		files[name] = data
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", dir, err)
	}
	return files, nil
}
