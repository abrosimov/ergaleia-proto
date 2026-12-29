package check_test

import (
	"fmt"
	"strings"
	"testing"
	"testing/fstest"

	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protodesc"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/descriptorpb"

	"github.com/abrosimov/ergaleia-proto/tools/schemacheck/internal/check"
)

const (
	cataloguePath   = "ergaleia/schemacatalogue/v1/catalogue.proto"
	revisionDir     = "ergaleia/third_party/antigravity/v1_6_4"
	stepMessage     = "antigravity.v1_6_4.Step"
	metadataMessage = "antigravity.v1_6_4.Metadata"
)

var goodSHA = strings.Repeat("a", 64)

type message struct {
	name   string
	fields []string
}

func stringField(name string, number int32) *descriptorpb.FieldDescriptorProto {
	return &descriptorpb.FieldDescriptorProto{
		Name:   proto.String(name),
		Number: proto.Int32(number),
		Label:  descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(),
		Type:   descriptorpb.FieldDescriptorProto_TYPE_STRING.Enum(),
	}
}

func boolField(name string, number int32) *descriptorpb.FieldDescriptorProto {
	return &descriptorpb.FieldDescriptorProto{
		Name:   proto.String(name),
		Number: proto.Int32(number),
		Label:  descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(),
		Type:   descriptorpb.FieldDescriptorProto_TYPE_BOOL.Enum(),
	}
}

func catalogueFile() *descriptorpb.FileDescriptorProto {
	return catalogueFileWith(func(*descriptorpb.DescriptorProto, *descriptorpb.DescriptorProto) {})
}

func catalogueFileWith(mutate func(catalogue, entry *descriptorpb.DescriptorProto)) *descriptorpb.FileDescriptorProto {
	catalogue := &descriptorpb.DescriptorProto{
		Name: proto.String("Catalogue"),
		Field: []*descriptorpb.FieldDescriptorProto{{
			Name:     proto.String("entries"),
			Number:   proto.Int32(1),
			Label:    descriptorpb.FieldDescriptorProto_LABEL_REPEATED.Enum(),
			Type:     descriptorpb.FieldDescriptorProto_TYPE_MESSAGE.Enum(),
			TypeName: proto.String(".ergaleia.schemacatalogue.v1.Entry"),
		}},
	}
	entry := &descriptorpb.DescriptorProto{
		Name: proto.String("Entry"),
		Field: []*descriptorpb.FieldDescriptorProto{
			stringField("vendor", 1),
			stringField("app_version", 2),
			stringField("schema_revision", 3),
			stringField("step_message", 4),
			stringField("metadata_message", 5),
			stringField("source_sha256", 6),
			boolField("later_versions", 7),
		},
	}
	mutate(catalogue, entry)
	return &descriptorpb.FileDescriptorProto{
		Name:        proto.String(cataloguePath),
		Package:     proto.String("ergaleia.schemacatalogue.v1"),
		Syntax:      proto.String("proto3"),
		MessageType: []*descriptorpb.DescriptorProto{catalogue, entry},
	}
}

func protoFile(name, pkg string, messages ...message) *descriptorpb.FileDescriptorProto {
	file := &descriptorpb.FileDescriptorProto{
		Name:    proto.String(name),
		Package: proto.String(pkg),
		Syntax:  proto.String("proto3"),
	}
	for _, m := range messages {
		d := &descriptorpb.DescriptorProto{Name: proto.String(m.name)}
		for i, f := range m.fields {
			d.Field = append(d.Field, stringField(f, int32(i+1)))
		}
		file.MessageType = append(file.MessageType, d)
	}
	return file
}

func vendorFile() *descriptorpb.FileDescriptorProto {
	file := protoFile(revisionDir+"/step.proto", "antigravity.v1_6_4",
		message{"Step", []string{"id"}},
		message{"Metadata", []string{"id"}},
	)
	file.EnumType = []*descriptorpb.EnumDescriptorProto{{
		Name:  proto.String("Kind"),
		Value: []*descriptorpb.EnumValueDescriptorProto{{Name: proto.String("KIND_UNSPECIFIED"), Number: proto.Int32(0)}},
	}}
	return file
}

func unknownVarint(number protowire.Number, value uint64) []byte {
	return protowire.AppendVarint(protowire.AppendTag(nil, number, protowire.VarintType), value)
}

const (
	recordFieldNumber = 51062
	recordOptionName  = "ergaleia.logformat.v1.record"
	messageOptionsRef = ".google.protobuf.MessageOptions"
	fieldOptionsRef   = ".google.protobuf.FieldOptions"
	laterDir          = "ergaleia/third_party/claude/v1"
)

// recordOptions carries the record option as the image does: an unknown field of the options
// message, because the option's extension is registered in no binary here.
func recordOptions(wire protowire.Type) *descriptorpb.MessageOptions {
	var raw []byte
	if wire == protowire.BytesType {
		discriminator := protowire.AppendString(protowire.AppendTag(nil, 1, protowire.BytesType), "type")
		discriminator = protowire.AppendString(protowire.AppendTag(discriminator, 2, protowire.BytesType), "user")
		selector := protowire.AppendBytes(protowire.AppendTag(nil, 1, protowire.BytesType), discriminator)
		raw = protowire.AppendBytes(protowire.AppendTag(nil, recordFieldNumber, protowire.BytesType), selector)
	} else {
		raw = unknownVarint(recordFieldNumber, 1)
	}
	options := &descriptorpb.MessageOptions{}
	options.ProtoReflect().SetUnknown(protoreflect.RawFields(raw))
	return options
}

func plainMessage(name string, nested ...*descriptorpb.DescriptorProto) *descriptorpb.DescriptorProto {
	return &descriptorpb.DescriptorProto{
		Name:       proto.String(name),
		Field:      []*descriptorpb.FieldDescriptorProto{stringField("id", 1)},
		NestedType: nested,
	}
}

func recordMessage(name string, nested ...*descriptorpb.DescriptorProto) *descriptorpb.DescriptorProto {
	m := plainMessage(name, nested...)
	m.Options = recordOptions(protowire.BytesType)
	return m
}

func messageFile(name, pkg string, messages ...*descriptorpb.DescriptorProto) *descriptorpb.FileDescriptorProto {
	return &descriptorpb.FileDescriptorProto{
		Name:        proto.String(name),
		Package:     proto.String(pkg),
		Syntax:      proto.String("proto3"),
		MessageType: messages,
	}
}

// logformatFiles declares the record option the way record.proto does, extending extendee.
func logformatFiles(extendee string) []*descriptorpb.FileDescriptorProto {
	record := messageFile("ergaleia/logformat/v1/record.proto", "ergaleia.logformat.v1", plainMessage("RecordSelector"))
	record.Dependency = []string{"google/protobuf/descriptor.proto"}
	record.Extension = []*descriptorpb.FieldDescriptorProto{{
		Name:     proto.String("record"),
		Number:   proto.Int32(recordFieldNumber),
		Label:    descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(),
		Type:     descriptorpb.FieldDescriptorProto_TYPE_MESSAGE.Enum(),
		TypeName: proto.String(".ergaleia.logformat.v1.RecordSelector"),
		Extendee: proto.String(extendee),
	}}
	return []*descriptorpb.FileDescriptorProto{protodesc.ToFileDescriptorProto(descriptorpb.File_google_protobuf_descriptor_proto), record}
}

func recordImage(t *testing.T, extendee string, files ...*descriptorpb.FileDescriptorProto) check.Image {
	t.Helper()
	all := append([]*descriptorpb.FileDescriptorProto{catalogueFile()}, logformatFiles(extendee)...)
	return mustImage(t, append(all, files...)...)
}

func marshalSet(t *testing.T, files ...*descriptorpb.FileDescriptorProto) []byte {
	t.Helper()
	data, err := proto.Marshal(&descriptorpb.FileDescriptorSet{File: files})
	if err != nil {
		t.Fatalf("marshalling a FileDescriptorSet: %v", err)
	}
	return data
}

func mustImage(t *testing.T, files ...*descriptorpb.FileDescriptorProto) check.Image {
	t.Helper()
	img, err := check.LoadImage("image.binpb", marshalSet(t, files...))
	if err != nil {
		t.Fatalf("LoadImage: %v", err)
	}
	return img
}

type entry struct {
	vendor, appVersion, revision, step, metadata, sha string
	laterVersions                                     bool
}

func validEntry() entry {
	return entry{
		vendor:     "antigravity",
		appVersion: "1.6.4",
		revision:   "v1_6_4",
		step:       stepMessage,
		metadata:   metadataMessage,
		sha:        goodSHA,
	}
}

func laterEntry() entry {
	return entry{vendor: "claude", appVersion: "2.1.132", revision: "v1", laterVersions: true}
}

func (e entry) text() string {
	text := fmt.Sprintf(`entries {
  vendor: %q
  app_version: %q
  schema_revision: %q
  step_message: %q
  metadata_message: %q
  source_sha256: %q
`, e.vendor, e.appVersion, e.revision, e.step, e.metadata, e.sha)
	if e.laterVersions {
		text += "  later_versions: true\n"
	}
	return text + "}\n"
}

func catalogueText(entries ...entry) string {
	var b strings.Builder
	for _, e := range entries {
		b.WriteString(e.text())
	}
	return b.String()
}

func tree(files map[string]string) fstest.MapFS {
	m := fstest.MapFS{}
	for name, content := range files {
		m[name] = &fstest.MapFile{Data: []byte(content)}
	}
	return m
}

func requireProblems(t *testing.T, got []check.Problem, want ...string) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("got %d problems, want %d\ngot:\n%s", len(got), len(want), formatProblems(got))
	}
	for i, w := range want {
		if !strings.Contains(got[i].String(), w) {
			t.Errorf("problem %d = %q, want it to contain %q", i+1, got[i].String(), w)
		}
	}
}

func requireOneProblem(t *testing.T, got []check.Problem, where, what string) {
	t.Helper()
	if len(got) != 1 {
		t.Fatalf("got %d problems, want 1\n%s", len(got), formatProblems(got))
	}
	if got[0].Where != where || !strings.Contains(got[0].What, what) {
		t.Errorf("problem = %q, want Where %q and What containing %q", got[0].String(), where, what)
	}
}

func requireNoProblems(t *testing.T, got []check.Problem) {
	t.Helper()
	if len(got) != 0 {
		t.Fatalf("got problems, want none:\n%s", formatProblems(got))
	}
}

func formatProblems(problems []check.Problem) string {
	var b strings.Builder
	for _, p := range problems {
		b.WriteString("  " + p.String() + "\n")
	}
	return b.String()
}
