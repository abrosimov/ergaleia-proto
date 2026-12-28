package check

import (
	"errors"
	"fmt"
	"io/fs"
	"path"
	"strings"

	"google.golang.org/protobuf/encoding/prototext"
	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/dynamicpb"
)

const catalogueMessage protoreflect.FullName = "ergaleia.schemacatalogue.v1.Catalogue"

const entriesField protoreflect.Name = "entries"

const laterVersionsField protoreflect.Name = "later_versions"

const (
	recordOption   protoreflect.FullName = "ergaleia.logformat.v1.record"
	messageOptions protoreflect.FullName = "google.protobuf.MessageOptions"
)

var entryFields = []protoreflect.Name{
	"vendor",
	"app_version",
	"schema_revision",
	"step_message",
	"metadata_message",
	"source_sha256",
}

type Entry struct {
	Vendor          string
	AppVersion      string
	SchemaRevision  string
	StepMessage     string
	MetadataMessage string
	SourceSHA256    string
	LaterVersions   bool
}

type entryKey struct {
	vendor     string
	appVersion string
}

func (e Entry) key() entryKey {
	return entryKey{vendor: e.Vendor, appVersion: e.AppVersion}
}

func (e Entry) revisionDir() (string, bool) {
	if !isPathSegment(e.Vendor) || !isPathSegment(e.SchemaRevision) {
		return "", false
	}
	return path.Join(vendorRoot, e.Vendor, e.SchemaRevision), true
}

func entryWhere(catalogue string, index int, e Entry) string {
	return fmt.Sprintf("%s: entry %d (vendor %q, app_version %q)", catalogue, index+1, e.Vendor, e.AppVersion)
}

func CheckCatalogue(img Image, catalogue File, protoRoot Dir) []Problem {
	md, err := catalogueDescriptor(img)
	if err != nil {
		return []Problem{{Where: img.Name, What: err.Error()}}
	}
	entries, err := parseEntries(md, catalogue.Data, false)
	if err != nil {
		return []Problem{{Where: catalogue.Name, What: "does not parse as " + string(catalogueMessage) + ": " + err.Error()}}
	}

	var problems []Problem
	first := make(map[entryKey]int, len(entries))
	for i, e := range entries {
		where := entryWhere(catalogue.Name, i, e)
		for _, what := range checkEntry(img, protoRoot, e) {
			problems = append(problems, Problem{Where: where, What: what})
		}
		if e.Vendor == "" || e.AppVersion == "" {
			continue
		}
		if j, seen := first[e.key()]; seen {
			problems = append(problems, Problem{Where: where, What: fmt.Sprintf("duplicates entry %d: (vendor, app_version) must be unique", j+1)})
			continue
		}
		first[e.key()] = i
	}
	return append(problems, uncatalogued(catalogue.Name, protoRoot, entries)...)
}

func uncatalogued(catalogue string, protoRoot Dir, entries []Entry) []Problem {
	type revisionKey struct{ vendor, revision string }
	vendorsWithEntries := make(map[string]bool, len(entries))
	revisionsWithEntries := make(map[revisionKey]bool, len(entries))
	for _, e := range entries {
		vendorsWithEntries[e.Vendor] = true
		revisionsWithEntries[revisionKey{e.Vendor, e.SchemaRevision}] = true
	}

	vendors, err := fs.ReadDir(protoRoot.FS, vendorRoot)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return []Problem{{Where: path.Join(protoRoot.Name, vendorRoot), What: "cannot read: " + err.Error()}}
	}
	var problems []Problem
	for _, v := range vendors {
		if !v.IsDir() {
			continue
		}
		vendorDir := path.Join(vendorRoot, v.Name())
		revisions, err := fs.ReadDir(protoRoot.FS, vendorDir)
		if err != nil {
			problems = append(problems, Problem{Where: path.Join(protoRoot.Name, vendorDir), What: "cannot read: " + err.Error()})
			continue
		}
		var revisionDirs int
		for _, r := range revisions {
			if !r.IsDir() {
				continue
			}
			revisionDirs++
			if !revisionsWithEntries[revisionKey{v.Name(), r.Name()}] {
				problems = append(problems, Problem{
					Where: path.Join(protoRoot.Name, vendorDir, r.Name()),
					What:  "revision directory has no entry in " + catalogue,
				})
			}
		}
		if revisionDirs == 0 && !vendorsWithEntries[v.Name()] {
			problems = append(problems, Problem{
				Where: path.Join(protoRoot.Name, vendorDir),
				What:  "vendor directory has no revision directory and no entry in " + catalogue,
			})
		}
	}
	return problems
}

func checkEntry(img Image, protoRoot Dir, e Entry) []string {
	var problems []string
	for _, f := range []struct {
		name  string
		value string
	}{
		{"vendor", e.Vendor},
		{"app_version", e.AppVersion},
		{"schema_revision", e.SchemaRevision},
	} {
		if f.value == "" {
			problems = append(problems, f.name+" is empty")
		}
	}
	if e.Vendor != "" && !isPathSegment(e.Vendor) {
		problems = append(problems, fmt.Sprintf("vendor %q is not a single path segment", e.Vendor))
	}
	if e.SchemaRevision != "" && !isPathSegment(e.SchemaRevision) {
		problems = append(problems, fmt.Sprintf("schema_revision %q is not a single path segment", e.SchemaRevision))
	}

	dir, dirKnown := e.revisionDir()
	dirExists := false
	if dirKnown {
		info, err := fs.Stat(protoRoot.FS, dir)
		dirExists = err == nil && info.IsDir()
		if !dirExists {
			problems = append(problems, fmt.Sprintf("revision directory %s does not exist", path.Join(protoRoot.Name, dir)))
		}
	}

	if e.LaterVersions {
		for _, f := range []struct {
			name  string
			value string
		}{
			{"step_message", e.StepMessage},
			{"metadata_message", e.MetadataMessage},
			{"source_sha256", e.SourceSHA256},
		} {
			if f.value != "" {
				problems = append(problems, fmt.Sprintf("%s is %q; an entry with later_versions leaves it empty", f.name, f.value))
			}
		}
		if dirExists {
			if what := checkRecordRevision(img, dir); what != "" {
				problems = append(problems, what)
			}
		}
		return problems
	}

	if e.StepMessage == "" {
		problems = append(problems, "step_message is empty")
	} else if what := checkMessage(img, "step_message", e.StepMessage, dir); what != "" {
		problems = append(problems, what)
	}
	if e.MetadataMessage != "" {
		if what := checkMessage(img, "metadata_message", e.MetadataMessage, dir); what != "" {
			problems = append(problems, what)
		}
	}

	if !isLowerHexSHA256(e.SourceSHA256) {
		problems = append(problems, fmt.Sprintf("source_sha256 %q is not 64 lowercase hexadecimal characters", e.SourceSHA256))
	}
	return problems
}

func checkRecordRevision(img Image, dir string) string {
	d, err := img.Files.FindDescriptorByName(recordOption)
	xd, ok := d.(protoreflect.ExtensionDescriptor)
	if err != nil || !ok || xd.ContainingMessage().FullName() != messageOptions {
		return fmt.Sprintf("later_versions needs a revision of JSON records, but the image %s has no message option %s", img.Name, recordOption)
	}
	var found bool
	var readErr error
	img.Files.RangeFiles(func(f protoreflect.FileDescriptor) bool {
		if !strings.HasPrefix(f.Path(), dir+"/") {
			return true
		}
		found, readErr = hasRecordMessage(f.Messages(), xd.Number())
		return !found && readErr == nil
	})
	switch {
	case readErr != nil:
		return fmt.Sprintf("reading the message options under %s: %v", dir, readErr)
	case !found:
		return fmt.Sprintf("later_versions needs a revision of JSON records, but no message under %s carries the option %s", dir, recordOption)
	default:
		return ""
	}
}

func hasRecordMessage(messages protoreflect.MessageDescriptors, option protoreflect.FieldNumber) (bool, error) {
	for i := range messages.Len() {
		md := messages.Get(i)
		has, err := carriesOption(md.Options(), option)
		if err != nil {
			return false, fmt.Errorf("%s: %w", md.FullName(), err)
		}
		if has {
			return true, nil
		}
		if has, err := hasRecordMessage(md.Messages(), option); has || err != nil {
			return has, err
		}
	}
	return false, nil
}

// carriesOption reads the wire form because the image's extensions are not registered in this
// binary, so the option is an unknown field of the options message.
func carriesOption(options proto.Message, option protoreflect.FieldNumber) (bool, error) {
	data, err := proto.Marshal(options)
	if err != nil {
		return false, fmt.Errorf("encoding the options: %w", err)
	}
	for len(data) > 0 {
		number, typ, n := protowire.ConsumeTag(data)
		if n < 0 {
			return false, protowire.ParseError(n)
		}
		if number == option && typ == protowire.BytesType {
			return true, nil
		}
		m := protowire.ConsumeFieldValue(number, typ, data[n:])
		if m < 0 {
			return false, protowire.ParseError(m)
		}
		data = data[n+m:]
	}
	return false, nil
}

// checkMessage skips the location check when dir is empty, because the entry names no valid revision.
func checkMessage(img Image, field, name, dir string) string {
	fullName := protoreflect.FullName(name)
	if !fullName.IsValid() {
		return fmt.Sprintf("%s %q is not a valid fully qualified message name", field, name)
	}
	d, err := img.Files.FindDescriptorByName(fullName)
	if err != nil {
		return fmt.Sprintf("%s %s is not in the image %s", field, name, img.Name)
	}
	md, ok := d.(protoreflect.MessageDescriptor)
	if !ok {
		return fmt.Sprintf("%s %s is not a message", field, name)
	}
	if dir == "" {
		return ""
	}
	if file := md.ParentFile().Path(); !strings.HasPrefix(file, dir+"/") {
		return fmt.Sprintf("%s %s is defined in %s, outside the revision directory %s", field, name, file, dir)
	}
	return ""
}

func isLowerHexSHA256(s string) bool {
	if len(s) != 64 {
		return false
	}
	for _, c := range []byte(s) {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

func catalogueDescriptor(img Image) (protoreflect.MessageDescriptor, error) {
	d, err := img.Files.FindDescriptorByName(catalogueMessage)
	if err != nil {
		return nil, fmt.Errorf("message %s is not in the image", catalogueMessage)
	}
	md, ok := d.(protoreflect.MessageDescriptor)
	if !ok {
		return nil, fmt.Errorf("%s is not a message", catalogueMessage)
	}
	entries := md.Fields().ByName(entriesField)
	if entries == nil || !entries.IsList() || entries.Message() == nil {
		return nil, fmt.Errorf("%s has no repeated message field %s", catalogueMessage, entriesField)
	}
	entry := entries.Message()
	for _, name := range entryFields {
		f := entry.Fields().ByName(name)
		if f == nil || f.Kind() != protoreflect.StringKind || f.IsList() {
			return nil, fmt.Errorf("%s has no singular string field %s", entry.FullName(), name)
		}
	}
	if f := entry.Fields().ByName(laterVersionsField); f != nil && !isSingularBool(f) {
		return nil, fmt.Errorf("%s field %s is not a singular bool", entry.FullName(), laterVersionsField)
	}
	return md, nil
}

func parseCatalogue(md protoreflect.MessageDescriptor, data []byte, discardUnknown bool) (*dynamicpb.Message, error) {
	msg := dynamicpb.NewMessage(md)
	if err := (prototext.UnmarshalOptions{DiscardUnknown: discardUnknown}).Unmarshal(data, msg); err != nil {
		return nil, err
	}
	return msg, nil
}

func parseEntries(md protoreflect.MessageDescriptor, data []byte, discardUnknown bool) ([]Entry, error) {
	msg, err := parseCatalogue(md, data, discardUnknown)
	if err != nil {
		return nil, err
	}
	list := msg.Get(md.Fields().ByName(entriesField)).List()
	entries := make([]Entry, list.Len())
	for i := range list.Len() {
		m := list.Get(i).Message()
		entries[i] = Entry{
			Vendor:          stringField(m, "vendor"),
			AppVersion:      stringField(m, "app_version"),
			SchemaRevision:  stringField(m, "schema_revision"),
			StepMessage:     stringField(m, "step_message"),
			MetadataMessage: stringField(m, "metadata_message"),
			SourceSHA256:    stringField(m, "source_sha256"),
			LaterVersions:   boolField(m, laterVersionsField),
		}
	}
	return entries, nil
}

func stringField(m protoreflect.Message, name protoreflect.Name) string {
	f := m.Descriptor().Fields().ByName(name)
	if f == nil {
		return ""
	}
	return m.Get(f).String()
}

// boolField reads an absent field as false: the frozen check's descriptor and catalogues
// released before later_versions lack it.
func boolField(m protoreflect.Message, name protoreflect.Name) bool {
	f := m.Descriptor().Fields().ByName(name)
	if f == nil || !isSingularBool(f) {
		return false
	}
	return m.Get(f).Bool()
}

func isSingularBool(f protoreflect.FieldDescriptor) bool {
	return f.Kind() == protoreflect.BoolKind && !f.IsList()
}
